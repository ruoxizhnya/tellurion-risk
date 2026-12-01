package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"tellurion-risk/internal/rule"
)

// 名单真相与复核留痕的 PG 实现（V-31.P2/P6）。
//
// 单独一个类型而不是挂在 Store 上的第二套方法：`Tx` 在 rule.Store 与
// rule.BlacklistStore 上的回调签名不同，Go 不允许同名不同签的方法共存。
type BlacklistStore struct {
	db *sql.DB
}

var (
	_ rule.BlacklistStore = (*BlacklistStore)(nil)
	_ rule.BlacklistStore = (*blacklistTx)(nil)
)

// NewBlacklistStore 构造名单 Store。db 的生命周期由调用方管理。
func NewBlacklistStore(db *sql.DB) *BlacklistStore { return &BlacklistStore{db: db} }

// Tx 开启数据库事务并把事务视图交给回调；回调返回错误即回滚。
func (s *BlacklistStore) Tx(ctx context.Context, fn func(rule.BlacklistStore) error) error {
	return inTx(ctx, s.db, func(tx *sql.Tx) error { return fn(&blacklistTx{q: tx}) })
}

type blacklistTx struct {
	q querier
}

func (t *blacklistTx) Tx(_ context.Context, fn func(rule.BlacklistStore) error) error { return fn(t) }

const blacklistEntryCols = `symbol, reason, source, announce_time, effective_from, expires_at, severity, reviewer, status`

func scanBlacklistEntry(row rowScanner) (rule.BlacklistEntry, error) {
	var entry rule.BlacklistEntry
	if err := row.Scan(
		&entry.Symbol, &entry.Reason, &entry.Source, &entry.AnnounceTime,
		&entry.EffectiveFrom, &entry.ExpiresAt, &entry.Severity, &entry.Reviewer, &entry.Status); err != nil {
		return rule.BlacklistEntry{}, err
	}
	return entry, nil
}

// getBlacklistEntry 读某份名单的条目；事务内加行锁，避免并发复核读到半改状态。
func getBlacklistEntry(ctx context.Context, q querier, listID, symbol string, forUpdate bool) (rule.BlacklistEntry, error) {
	query := `SELECT ` + blacklistEntryCols + ` FROM risk.blacklist_entries WHERE list_id = $1 AND symbol = $2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	entry, err := scanBlacklistEntry(q.QueryRowContext(ctx, query, listID, symbol))
	if errors.Is(err, sql.ErrNoRows) {
		return rule.BlacklistEntry{}, fmt.Errorf("%w: %s/%s", rule.ErrBlacklistEntryNotFound, listID, symbol)
	}
	if err != nil {
		return rule.BlacklistEntry{}, err
	}
	return entry, nil
}

// listBlacklistEntries 返回某一份名单的全部条目（按 symbol 升序）：名单内容寻址的读面。
// 必须带 list_id 过滤：漏掉它就是多份名单共用一个内容 hash。
func listBlacklistEntries(ctx context.Context, q querier, listID string) ([]rule.BlacklistEntry, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+blacklistEntryCols+` FROM risk.blacklist_entries WHERE list_id = $1 ORDER BY symbol`, listID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]rule.BlacklistEntry, 0, 8)
	for rows.Next() {
		entry, err := scanBlacklistEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func putBlacklistEntry(ctx context.Context, q querier, listID string, entry rule.BlacklistEntry, updatedAt time.Time) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO risk.blacklist_entries
			(list_id, symbol, reason, source, announce_time, effective_from, expires_at, severity, reviewer, status, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (list_id, symbol) DO UPDATE SET
			reason         = EXCLUDED.reason,
			source         = EXCLUDED.source,
			announce_time  = EXCLUDED.announce_time,
			effective_from = EXCLUDED.effective_from,
			expires_at     = EXCLUDED.expires_at,
			severity       = EXCLUDED.severity,
			reviewer       = EXCLUDED.reviewer,
			status         = EXCLUDED.status,
			updated_at     = EXCLUDED.updated_at`,
		listID, entry.Symbol, entry.Reason, entry.Source, entry.AnnounceTime, entry.EffectiveFrom,
		entry.ExpiresAt, entry.Severity, entry.Reviewer, entry.Status, updatedAt)
	return err
}

func appendBlacklistReview(ctx context.Context, q querier, rec rule.BlacklistReview) (int64, error) {
	var approvalSeq any
	if rec.ApprovalSeq > 0 {
		approvalSeq = rec.ApprovalSeq
	}
	var seq int64
	err := q.QueryRowContext(ctx, `
		INSERT INTO risk.blacklist_reviews
			(list_id, symbol, kind, status, reason, approval_seq, actor, decided_by, at, decided_at, entry_announce_time)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING seq`,
		rec.ListID, rec.Symbol, rec.Kind, rec.Status, rec.Reason, approvalSeq,
		rec.Actor, rec.DecidedBy, rec.At, nullableTime(rec.DecidedAt), nullableTime(rec.EntryAnnounceTime)).Scan(&seq)
	return seq, err
}

const blacklistReviewCols = `seq, list_id, symbol, kind, status, reason, COALESCE(approval_seq, 0), actor, decided_by, at, decided_at, entry_announce_time`

func scanBlacklistReview(row rowScanner) (rule.BlacklistReview, error) {
	var (
		rec          rule.BlacklistReview
		decidedAt    sql.NullTime
		announceTime sql.NullTime
	)
	if err := row.Scan(&rec.Seq, &rec.ListID, &rec.Symbol, &rec.Kind, &rec.Status, &rec.Reason,
		&rec.ApprovalSeq, &rec.Actor, &rec.DecidedBy, &rec.At, &decidedAt, &announceTime); err != nil {
		return rule.BlacklistReview{}, err
	}
	if decidedAt.Valid {
		at := decidedAt.Time
		rec.DecidedAt = &at
	}
	if announceTime.Valid {
		at := announceTime.Time
		rec.EntryAnnounceTime = &at
	}
	return rec, nil
}

func getBlacklistReview(ctx context.Context, q querier, listID, symbol string, seq int64, forUpdate bool) (rule.BlacklistReview, error) {
	query := `SELECT ` + blacklistReviewCols + ` FROM risk.blacklist_reviews WHERE list_id = $1 AND symbol = $2 AND seq = $3`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	rec, err := scanBlacklistReview(q.QueryRowContext(ctx, query, listID, symbol, seq))
	if errors.Is(err, sql.ErrNoRows) {
		return rule.BlacklistReview{}, fmt.Errorf("%w: %s/%s#%d", rule.ErrBlacklistReviewNotFound, listID, symbol, seq)
	}
	if err != nil {
		return rule.BlacklistReview{}, err
	}
	return rec, nil
}

func putBlacklistReview(ctx context.Context, q querier, rec rule.BlacklistReview) error {
	res, err := q.ExecContext(ctx, `
		UPDATE risk.blacklist_reviews
		SET status = $1, decided_by = $2, decided_at = $3
		WHERE seq = $4`,
		rec.Status, rec.DecidedBy, nullableTime(rec.DecidedAt), rec.Seq)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: %s#%d", rule.ErrBlacklistReviewNotFound, rec.Symbol, rec.Seq)
	}
	return nil
}

func listBlacklistReviews(ctx context.Context, q querier, listID, symbol string) ([]rule.BlacklistReview, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+blacklistReviewCols+` FROM risk.blacklist_reviews WHERE list_id = $1 AND symbol = $2 ORDER BY seq`,
		listID, symbol)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]rule.BlacklistReview, 0, 4)
	for rows.Next() {
		rec, err := scanBlacklistReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetBlacklistEntry 返回某份名单的条目。
func (s *BlacklistStore) GetBlacklistEntry(ctx context.Context, listID, symbol string) (rule.BlacklistEntry, error) {
	return getBlacklistEntry(ctx, s.db, listID, symbol, false)
}

// PutBlacklistEntry 按 (list_id, symbol) upsert 条目。
func (s *BlacklistStore) PutBlacklistEntry(ctx context.Context, listID string, entry rule.BlacklistEntry, updatedAt time.Time) error {
	return putBlacklistEntry(ctx, s.db, listID, entry, updatedAt)
}

// AppendBlacklistReview 追加留痕并返回序号。
func (s *BlacklistStore) AppendBlacklistReview(ctx context.Context, rec rule.BlacklistReview) (int64, error) {
	return appendBlacklistReview(ctx, s.db, rec)
}

// GetBlacklistReview 按 symbol + seq 取留痕。
func (s *BlacklistStore) GetBlacklistReview(ctx context.Context, listID, symbol string, seq int64) (rule.BlacklistReview, error) {
	return getBlacklistReview(ctx, s.db, listID, symbol, seq, false)
}

// PutBlacklistReview 状态跃迁写回。
func (s *BlacklistStore) PutBlacklistReview(ctx context.Context, rec rule.BlacklistReview) error {
	return putBlacklistReview(ctx, s.db, rec)
}

// ListBlacklistReviews 按 seq 升序返回某标的的留痕。
func (s *BlacklistStore) ListBlacklistReviews(ctx context.Context, listID, symbol string) ([]rule.BlacklistReview, error) {
	return listBlacklistReviews(ctx, s.db, listID, symbol)
}

// ListBlacklistEntries 返回某份名单的条目（按 symbol 升序）。
func (s *BlacklistStore) ListBlacklistEntries(ctx context.Context, listID string) ([]rule.BlacklistEntry, error) {
	return listBlacklistEntries(ctx, s.db, listID)
}

// 事务视图：读加行锁（并发复核不会双写），写复用同一组语句。
func (t *blacklistTx) GetBlacklistEntry(ctx context.Context, listID, symbol string) (rule.BlacklistEntry, error) {
	return getBlacklistEntry(ctx, t.q, listID, symbol, true)
}

func (t *blacklistTx) PutBlacklistEntry(ctx context.Context, listID string, entry rule.BlacklistEntry, updatedAt time.Time) error {
	return putBlacklistEntry(ctx, t.q, listID, entry, updatedAt)
}

func (t *blacklistTx) AppendBlacklistReview(ctx context.Context, rec rule.BlacklistReview) (int64, error) {
	return appendBlacklistReview(ctx, t.q, rec)
}

func (t *blacklistTx) GetBlacklistReview(ctx context.Context, listID, symbol string, seq int64) (rule.BlacklistReview, error) {
	return getBlacklistReview(ctx, t.q, listID, symbol, seq, true)
}

func (t *blacklistTx) PutBlacklistReview(ctx context.Context, rec rule.BlacklistReview) error {
	return putBlacklistReview(ctx, t.q, rec)
}

func (t *blacklistTx) ListBlacklistReviews(ctx context.Context, listID, symbol string) ([]rule.BlacklistReview, error) {
	return listBlacklistReviews(ctx, t.q, listID, symbol)
}

func (t *blacklistTx) ListBlacklistEntries(ctx context.Context, listID string) ([]rule.BlacklistEntry, error) {
	return listBlacklistEntries(ctx, t.q, listID)
}
