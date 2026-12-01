package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"tellurion-risk/internal/breaker"
	"tellurion-risk/internal/event"
	"tellurion-risk/internal/rule"
)

// MaxBodyBytes 是单个请求体上限。管理面只有小 JSON。
const MaxBodyBytes = 1 << 20

// Server 是规则真相源的 HTTP 面（4 个规则管理端点 + 3 个快照端点 + 审计读 +
// 事件回传 + 熔断指令 + 3 个监控端点 + 4 个黑名单复核端点）。monitor/* 只读
// risk.risk_events 做聚合与报表，检测器仍在 core 进程内（ADR-0004）。所有端点都过鉴权闸（fail-closed）。
type Server struct {
	svc        *rule.Service
	events     *event.Service
	breakers   *breaker.Service
	blacklist  *rule.BlacklistService
	authorizer Authorizer
	readiness  func(context.Context) error
	limiter    *rateLimiter
	mux        *http.ServeMux
	// eventIngestConfigured 是本部署对「上游 core 已打开事件回传并接入本仓」的
	// **声明**（G4）。本仓看不见 core 的 `risk_service.events_enabled`，所以它不是
	// 探测值；monitor 响应原样回显它，用来区分「空集 = 未接入」与「空集 = 没触发」。
	eventIngestConfigured bool
}

// Option 按需装配可选服务（事件 / 熔断）、鉴权闸、就绪检查与限流。
// 事件 / 熔断不装配则不注册路由；鉴权闸不装配则一律拒绝服务（fail-closed）。
type Option func(*Server)

// WithReadiness 注入就绪检查（G1）。不注入 ⇒ `/readyz` 按「内存档已就绪」返回 200。
func WithReadiness(check func(context.Context) error) Option {
	return func(s *Server) { s.readiness = check }
}

// WithEvents 装配 X3c 事件回传端点。
func WithEvents(svc *event.Service) Option {
	return func(s *Server) { s.events = svc }
}

// WithEventIngestConfigured 声明上游 core 的事件回传链路已接入（G4，默认 false）。
// 默认值与 core 出厂 `risk_service.events_enabled=false` 对齐：默认部署下
// monitor 的空集是「未接入」；只有声明为 true 时，空集才表示「已接入但没触发」。
// 允许误声明，但**不允许**把两者混为一谈（空集必须可判别）。
func WithEventIngestConfigured(configured bool) Option {
	return func(s *Server) { s.eventIngestConfigured = configured }
}

// WithBreakers 装配 X3d 熔断指令端点。
func WithBreakers(svc *breaker.Service) Option {
	return func(s *Server) { s.breakers = svc }
}

// WithBlacklist 装配 V-31 名单复核端点（申诉 / 审批 / 移除 / 历史）。
// 不装配 ⇒ 四条路由不注册（与 events / breakers 同口径），不存在「半套复核面」。
func WithBlacklist(svc *rule.BlacklistService) Option {
	return func(s *Server) { s.blacklist = svc }
}

// WithRateLimit 覆盖默认限流（每秒 perSecond 个令牌、突发 burst）。
// perSecond <= 0 或 burst <= 0 ⇒ 关闭限流（仅测试用）。
func WithRateLimit(perSecond float64, burst int) Option {
	return func(s *Server) {
		if perSecond <= 0 || burst <= 0 {
			s.limiter = nil
			return
		}
		s.limiter = newRateLimiter(perSecond, float64(burst))
	}
}

// routeSpec 是「注册模式 + handler」。路由表与 policy 表由守卫测试双向对拍，
// 因此注册必须走同一份列表，不允许在别处零散 Handle。
type routeSpec struct {
	pattern string
	handler http.HandlerFunc
}

// routes 返回本 Server 实际注册的路由表。可选服务未装配时对应路由不出现。
func (s *Server) routes() []routeSpec {
	out := []routeSpec{
		{"POST /api/risk/rules", s.createRule},
		{"GET /api/risk/rules", s.listRules},
		{"PUT /api/risk/rules/{id}", s.updateRule},
		{"POST /api/risk/rules/{id}/approve", s.approveRule},
		{"POST /api/risk/resolve", s.resolve},
		{"GET /api/risk/snapshots/{hash}", s.getSnapshot},
		// bundle 与快照本体同一形状：规则包就是 canonical snapshot JSON，ParseBundle 直接吃
		//（run 前 1 次，按 hash 缓存永不失效）。
		{"GET /api/risk/snapshots/{hash}/bundle", s.getSnapshot},
		// 审计读：Store.ListAudit 的对外面（viewer）。
		{"GET /api/risk/audit", s.listAudit},
	}
	if s.events != nil {
		out = append(out,
			routeSpec{"POST /api/risk/events", s.ingestEvents},
			// 监控端点读的是跨账户 / 跨策略敞口与告警：同样过鉴权闸。
			routeSpec{"GET /api/risk/monitor/exposure", s.monitorExposure},
			routeSpec{"GET /api/risk/monitor/alerts", s.monitorAlerts},
			routeSpec{"POST /api/risk/monitor/evaluate", s.monitorEvaluate},
		)
	}
	if s.breakers != nil {
		out = append(out, routeSpec{"POST /api/risk/breakers", s.applyBreaker})
	}
	if s.blacklist != nil {
		out = append(out,
			routeSpec{"POST /api/risk/blacklist/{symbol}/appeals", s.submitAppeal},
			routeSpec{"POST /api/risk/blacklist/{symbol}/appeals/{seq}/approve", s.approveAppeal},
			routeSpec{"POST /api/risk/blacklist/{symbol}/removals", s.removeBlacklistEntry},
			routeSpec{"GET /api/risk/blacklist/{symbol}/reviews", s.listBlacklistReviews},
		)
	}
	return out
}

// routePatterns 只返回注册模式，守卫测试用它与 policy 表对拍。
func (s *Server) routePatterns() []string {
	specs := s.routes()
	out := make([]string, 0, len(specs))
	for _, spec := range specs {
		out = append(out, spec.pattern)
	}
	return out
}

// New 构造 Server 并注册路由。业务路由都挂 requireAuth（未装配 Authorizer → 503）；
// `/healthz` 与 `/readyz` 是公开探针（G1），不鉴权、不限流。
func New(svc *rule.Service, opts ...Option) *Server {
	s := &Server{svc: svc, mux: http.NewServeMux(), limiter: newRateLimiter(defaultRatePerSecond, defaultRateBurst)}
	for _, opt := range opts {
		opt(s)
	}
	s.mux.HandleFunc("GET /healthz", s.healthz)
	s.mux.HandleFunc("GET /readyz", s.readyz)
	for _, spec := range s.routes() {
		s.mux.Handle(spec.pattern, s.requireAuth(spec.handler))
	}
	return s
}

// Handler 返回 HTTP handler。
func (s *Server) Handler() http.Handler { return s.mux }

type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

type ruleBody struct {
	RuleID      string `json:"rule_id"`
	Revision    int    `json:"revision"`
	Status      string `json:"status"`
	VersionHash string `json:"version_hash"`
}

type listBody struct {
	Rules []rule.RuleView `json:"rules"`
	Count int             `json:"count"`
}

type auditBody struct {
	Audit []rule.AuditEntry `json:"audit"`
	Count int               `json:"count"`
}

type resolveBody struct {
	RiskRulesHash string        `json:"risk_rules_hash"`
	Snapshot      rule.Snapshot `json:"snapshot"`
}

type eventsEnvelope struct {
	Events []json.RawMessage `json:"events"`
}

type eventsResultBody struct {
	Accepted   int             `json:"accepted"`
	Duplicates int             `json:"duplicates"`
	Failed     []event.Failure `json:"failed,omitempty"`
	Code       string          `json:"code,omitempty"`
}

type breakerBody struct {
	BreakerID string `json:"breaker_id"`
	Status    string `json:"status"`
}

func (s *Server) createRule(w http.ResponseWriter, r *http.Request) {
	var req rule.CreateRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeInvalidParams(w, err)
		return
	}
	req.Actor = actorOf(r)
	def, rev, created, err := s.svc.Create(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, ruleBody{
		RuleID:      def.RuleID,
		Revision:    rev.Revision,
		Status:      string(rev.Status),
		VersionHash: rev.VersionHash,
	})
}

func (s *Server) updateRule(w http.ResponseWriter, r *http.Request) {
	var req rule.UpdateRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeInvalidParams(w, err)
		return
	}
	pathID := r.PathValue("id")
	if req.RuleID == "" {
		req.RuleID = pathID
	}
	if req.RuleID != pathID {
		writeInvalidParams(w, errors.New("rule_id in body does not match path"))
		return
	}
	req.Actor = actorOf(r)
	_, rev, err := s.svc.Update(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ruleBody{
		RuleID:      rev.RuleID,
		Revision:    rev.Revision,
		Status:      string(rev.Status),
		VersionHash: rev.VersionHash,
	})
}

func (s *Server) approveRule(w http.ResponseWriter, r *http.Request) {
	var req rule.ApproveRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeInvalidParams(w, err)
		return
	}
	pathID := r.PathValue("id")
	if req.RuleID == "" {
		req.RuleID = pathID
	}
	if req.RuleID != pathID {
		writeInvalidParams(w, errors.New("rule_id in body does not match path"))
		return
	}
	req.Actor = actorOf(r)
	_, rev, err := s.svc.Approve(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ruleBody{
		RuleID:      rev.RuleID,
		Revision:    rev.Revision,
		Status:      string(rev.Status),
		VersionHash: rev.VersionHash,
	})
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := rule.Filter{Scope: rule.Scope(q.Get("scope"))}
	switch q.Get("active") {
	case "", "false":
	case "true":
		filter.Active = true
	default:
		writeInvalidParams(w, errors.New("active must be true or false"))
		return
	}
	rules, err := s.svc.List(r.Context(), filter)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listBody{Rules: rules, Count: len(rules)})
}

// listAudit 返回某条规则的审计（写操作必留痕；actor 来自鉴权 claims，不自报）。
// 查询参数 rule_id 必填；空结果编码为 []，不是 null。
func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	ruleID := r.URL.Query().Get("rule_id")
	if ruleID == "" {
		writeInvalidParams(w, errors.New("rule_id is required"))
		return
	}
	entries, err := s.svc.Audit(r.Context(), ruleID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, auditBody{Audit: entries, Count: len(entries)})
}

// resolve 把 run 前引用解析成快照元数据（钉 hash 或 latest，二选一）。
func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	var req rule.ResolveRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeInvalidParams(w, err)
		return
	}
	snap, err := s.svc.Resolve(r.Context(), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resolveBody{RiskRulesHash: snap.RiskRulesHash, Snapshot: snap})
}

func (s *Server) getSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := s.svc.GetSnapshot(r.Context(), r.PathValue("hash"))
	if err != nil {
		writeError(w, err)
		return
	}
	// 强幂等：同一 hash 两次拉取字节一致（json.Marshal 对同一结构确定性编码）。
	writeJSON(w, http.StatusOK, snap)
}

// ingestEvents 回传一批裁决事件。整批不可解析 → 400；部分条目失败 → 207 partial_failure；
// 全部成功 → 200。事件回传不在热路径，端点是同步批量确认（调用方只重发 failed）。
func (s *Server) ingestEvents(w http.ResponseWriter, r *http.Request) {
	var req eventsEnvelope
	if err := decodeBody(w, r, &req); err != nil {
		writeInvalidParams(w, err)
		return
	}
	result, err := s.events.Ingest(r.Context(), req.Events, actorOf(r))
	if err != nil {
		if errors.Is(err, event.ErrInvalidParams) {
			writeInvalidParams(w, err)
			return
		}
		writeError(w, err)
		return
	}
	status := http.StatusOK
	body := eventsResultBody{Accepted: result.Accepted, Duplicates: result.Duplicates, Failed: result.Failed}
	if len(result.Failed) > 0 {
		status = http.StatusMultiStatus
		body.Code = "partial_failure"
	}
	writeJSON(w, status, body)
}

// applyBreaker 幂等下发一条熔断指令：
// 首次 → 200 {status:"applied"}；同键同载荷重放 → 200 {status:"already_applied"}；
// 同键不同载荷 → 409 idempotency_conflict；未知 action / scope 或字段非法 → 400 invalid_params。
func (s *Server) applyBreaker(w http.ResponseWriter, r *http.Request) {
	var cmd breaker.Command
	if err := decodeBody(w, r, &cmd); err != nil {
		writeInvalidParams(w, err)
		return
	}
	created, err := s.breakers.Apply(r.Context(), cmd)
	if err != nil {
		writeError(w, err)
		return
	}
	status := "already_applied"
	if created {
		status = "applied"
	}
	writeJSON(w, http.StatusOK, breakerBody{BreakerID: cmd.BreakerID, Status: status})
}

// decodeBody 严格解码：拒未知字段、拒尾随内容、限制体积。
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("request body is required")
		}
		return err
	}
	if dec.More() {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

// classify 把领域哨兵映射成 wire code（词表唯一真相 = docs/api-schema.md §2）。
func classify(err error) (int, string) {
	switch {
	case errors.Is(err, rule.ErrRuleNotFound):
		return http.StatusNotFound, "rule_not_found"
	case errors.Is(err, rule.ErrRevisionNotFound):
		return http.StatusNotFound, "revision_not_found"
	case errors.Is(err, rule.ErrRevisionConflict):
		return http.StatusConflict, "revision_conflict"
	case errors.Is(err, rule.ErrRevisionNotDraft):
		return http.StatusConflict, "revision_not_draft"
	case errors.Is(err, rule.ErrIdempotencyConflict):
		return http.StatusConflict, "idempotency_conflict"
	case errors.Is(err, rule.ErrInvalidRuleType):
		return http.StatusBadRequest, "invalid_rule_type"
	case errors.Is(err, rule.ErrInvalidScope), errors.Is(err, rule.ErrInvalidParams):
		return http.StatusBadRequest, "invalid_params"
	case errors.Is(err, rule.ErrSnapshotNotFound):
		return http.StatusNotFound, "snapshot_not_found"
	case errors.Is(err, rule.ErrNoApprovedRules):
		return http.StatusNotFound, "no_approved_rules"
	case errors.Is(err, rule.ErrSnapshotMismatch):
		// 内容寻址被破坏是服务端事故：500 + 告警（日志），细节不外吐。
		return http.StatusInternalServerError, "internal"
	case errors.Is(err, breaker.ErrIdempotencyConflict):
		return http.StatusConflict, "idempotency_conflict"
	case errors.Is(err, rule.ErrBlacklistEntryNotFound):
		return http.StatusNotFound, "blacklist_entry_not_found"
	case errors.Is(err, rule.ErrBlacklistReviewNotFound):
		return http.StatusNotFound, "blacklist_review_not_found"
	case errors.Is(err, rule.ErrBlacklistReviewConflict):
		return http.StatusConflict, "blacklist_review_conflict"
	case errors.Is(err, breaker.ErrInvalidParams),
		errors.Is(err, breaker.ErrInvalidAction),
		errors.Is(err, breaker.ErrInvalidScope):
		return http.StatusBadRequest, "invalid_params"
	case isDependencyUnavailable(err):
		// PG 不可达（停库 / 断连）：可判定、可重试，且必须与「服务端事故」区分，
		// 否则调用方会把「重启就能好」当成 500。非依赖类错误仍落到下面的 500。
		return http.StatusServiceUnavailable, "dependency_unavailable"
	default:
		return http.StatusInternalServerError, "internal"
	}
}

func writeInvalidParams(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error(), Code: "invalid_params"})
}

func writeError(w http.ResponseWriter, err error) {
	status, code := classify(err)
	// 4xx 的原文透传给调用方（便于修正请求），5xx 才隐藏细节。
	msg := err.Error()
	switch status {
	case http.StatusInternalServerError:
		log.Printf("httpapi: internal error: %v", err)
		msg = "internal error"
	case http.StatusServiceUnavailable:
		log.Printf("httpapi: dependency unavailable: %v", err)
		msg = "dependency unavailable"
	}
	writeJSON(w, status, errorBody{Error: msg, Code: code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("httpapi: encode response: %v", err)
	}
}
