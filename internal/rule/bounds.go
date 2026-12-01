package rule

import (
	"bytes"
	"encoding/json"
	"fmt"

	contractsrisk "github.com/ruoxizhnya/tellurion-contracts/risk"
)

// 本文件是 V-33 / I-V36（ADR-046 D1/D5）`parameter_bounds` 规则在 risk 侧的读写面。
//
// 边界：硬边界与熔断阈值的**形状、取值域与编码**唯一真相在 `contracts/risk`
// （`parameter_bounds.go`）。本仓不另持一份 struct、不另写一套域校验——风险服务与
// core 的裁剪器必须解码出同一组边界，否则「risk 认为合法、core 认为越界」只会在
// 真实下单被裁掉时才暴露。
//
// 熔断阈值的三态语义（I-V36.P2）：
//   - 缺键 / `null` ⇒ 未登记（`nil`）：消费方必须套保守默认**并告警**，契约不拍常数；
//   - 显式给值 ⇒ 必须落在合法域内，`0` 一律拒收（比例阈值写 0 = 一有亏损就熔断，
//     语义与「停用」相反）；
//   - 「未登记」必须可判定（`MissingCircuitThresholds`），本仓**不**在读写路径上
//     补任何默认值 —— 补了就看不出这份边界缺过什么。

// ParameterBounds 是 `parameter_bounds` params 的强类型视图（形状唯一真相在 contracts/risk）。
type ParameterBounds = contractsrisk.ParameterBounds

// ParseParameterBounds 严格解码并校验 `parameter_bounds` 的 params。
//
// 委托 `contracts/risk.ParseParameterBounds`：未知键 / 缺必填键 / 非对象 / 尾部多余内容
// 一律拒收；熔断阈值缺键或 `null` 解成 `nil`（未登记），显式 `0` 拒收。
func ParseParameterBounds(raw json.RawMessage) (ParameterBounds, error) {
	bounds, err := contractsrisk.ParseParameterBounds(raw)
	if err != nil {
		return ParameterBounds{}, fmt.Errorf("%w: %v", ErrInvalidParams, err)
	}
	return bounds, nil
}

// rejectUnknownBoundsKeys 是**读侧**校验：只拒契约形状外的键名，不重校取值域。
//
// 与写侧的差别是刻意的（同 params.go 的读侧口径）：历史快照按当年的边界写入，
// 用今天的取值域去卡它会让钉住的历史 `risk_rules_hash` 不可读。
func rejectUnknownBoundsKeys(rawParams json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(rawParams))
	dec.DisallowUnknownFields()
	var bounds ParameterBounds
	if err := dec.Decode(&bounds); err != nil {
		return fmt.Errorf("%w: parameter_bounds params: %v", ErrInvalidParams, err)
	}
	return nil
}

// CircuitThresholds 是三个熔断阈值的**可判定**视图：未登记就是 nil。
//
// 结构上不提供「默认值」字段：消费方要默认就自己按策略套，但必须先看 Missing
// 才能知道这份边界缺过什么（告警文本靠它点名）。
type CircuitThresholds struct {
	MaxDrawdownLimit     *float64
	DailyLossLimit       *float64
	ConsecutiveLossLimit *int
	// Missing 是未登记的键名（冻结顺序：max_drawdown_limit / daily_loss_limit /
	// consecutive_loss_limit）；全部登记时为 nil。
	Missing []string
}

// CircuitThresholdsOf 从边界取出熔断阈值三态视图（缺键 / null ⇒ nil，不补默认值）。
func CircuitThresholdsOf(bounds ParameterBounds) CircuitThresholds {
	return CircuitThresholds{
		MaxDrawdownLimit:     bounds.MaxDrawdownLimit,
		DailyLossLimit:       bounds.DailyLossLimit,
		ConsecutiveLossLimit: bounds.ConsecutiveLossLimit,
		Missing:              bounds.MissingCircuitThresholds(),
	}
}
