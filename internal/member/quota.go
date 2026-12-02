package member

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

const DefaultRunEstimate = 1.0

type QuotaPoolPatch struct {
	Name        *string
	Provider    *string
	Kind        *domain.QuotaPoolKind
	Unit        *string
	LimitValue  json.RawMessage
	UsedValue   json.RawMessage
	Measurement *domain.QuotaMeasurement
	WindowStart json.RawMessage
	ResetAt     json.RawMessage
	Archived    *bool
}

type CalibrationInput struct {
	UsedValue *float64
	Unit      string
	ResetAt   *time.Time
	Evidence  []domain.FixedRef
}

func ValidQuotaValue(value float64) bool {
	return value >= 0 && !math.IsInf(value, 0)
}

func ValidateNewQuotaPool(p domain.QuotaPool) error {
	if strings.TrimSpace(p.Name) == "" || !p.Kind.Valid() || strings.TrimSpace(p.Unit) == "" || !p.Measurement.Valid() {
		return fail(domain.ErrInvalidRequest, "pool name, kind, unit and measurement are required")
	}
	for _, v := range []*float64{p.LimitValue, p.UsedValue} {
		if v != nil && !ValidQuotaValue(*v) {
			return fail(domain.ErrInvalidRequest, "quota values must be finite and nonnegative")
		}
	}
	return nil
}

func patchNullable[T any](raw json.RawMessage, dst **T) error {
	if raw == nil {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fail(domain.ErrInvalidRequest, "invalid nullable quota field")
	}
	return nil
}

func ApplyQuotaPoolPatch(p domain.QuotaPool, patch QuotaPoolPatch) (domain.QuotaPool, error) {
	if patch.Name != nil {
		p.Name = *patch.Name
	}
	if patch.Provider != nil {
		p.Provider = *patch.Provider
	}
	if patch.Kind != nil {
		p.Kind = *patch.Kind
	}
	if patch.Unit != nil {
		p.Unit = *patch.Unit
	}
	if patch.Measurement != nil {
		p.Measurement = *patch.Measurement
	}
	if patch.Archived != nil {
		p.Archived = *patch.Archived
	}
	if err := patchNullable(patch.LimitValue, &p.LimitValue); err != nil {
		return p, err
	}
	if err := patchNullable(patch.UsedValue, &p.UsedValue); err != nil {
		return p, err
	}
	if err := patchNullable(patch.WindowStart, &p.WindowStart); err != nil {
		return p, err
	}
	if err := patchNullable(patch.ResetAt, &p.ResetAt); err != nil {
		return p, err
	}
	if err := ValidateNewQuotaPool(p); err != nil {
		return p, err
	}
	p.Version++
	return p, nil
}

func CheckPoolEligibility(p domain.QuotaPool, reserved, estimate float64, unknownQuotaAck bool) error {
	if !ValidQuotaValue(reserved) || !ValidQuotaValue(estimate) {
		return fail(domain.ErrInvalidRequest, "quota estimates must be finite and nonnegative")
	}
	if p.Archived {
		return fail(domain.ErrInvalidTransition, "quota pool archived")
	}
	if p.Measurement == domain.QuotaMeasurementUnknown || p.LimitValue == nil || p.UsedValue == nil {
		if !unknownQuotaAck {
			return fail(domain.ErrQuotaUnknown, "unknown quota requires acknowledgement")
		}
		return nil
	}
	if *p.UsedValue+reserved+estimate > *p.LimitValue {
		return fail(domain.ErrQuotaExceeded, "quota exceeded")
	}
	return nil
}

func ApplyUsageRecord(p domain.QuotaPool, usage domain.UsageRecord) (domain.QuotaPool, error) {
	if usage.PoolID != p.ID || usage.Unit != p.Unit || (usage.Amount != nil && !ValidQuotaValue(*usage.Amount)) {
		return p, fail(domain.ErrInvalidRequest, "usage pool, unit or amount invalid")
	}
	switch usage.Kind {
	case domain.UsageRecordKindReport:
		p.Measurement = domain.QuotaMeasurementReported
	case domain.UsageRecordKindEstimate:
		if p.Measurement == domain.QuotaMeasurementReported || p.Measurement == domain.QuotaMeasurementCalibrated {
			return p, nil
		}
		p.Measurement = domain.QuotaMeasurementEstimated
	default:
		return p, fail(domain.ErrInvalidRequest, "usage must be a report or an estimate")
	}
	if usage.Amount != nil {
		used := *usage.Amount
		if p.UsedValue != nil {
			used += *p.UsedValue
		}
		if !ValidQuotaValue(used) {
			return p, fail(domain.ErrInvalidRequest, "quota usage overflow")
		}
		p.UsedValue = &used
	}
	p.Version++
	return p, nil
}

func BuildCalibration(p domain.QuotaPool, input CalibrationInput, now time.Time) (domain.QuotaPool, domain.UsageRecord, error) {
	if len(input.Evidence) == 0 {
		return p, domain.UsageRecord{}, fail(domain.ErrInvalidRequest, "calibration evidence required")
	}
	p.UsedValue, p.Unit, p.ResetAt, p.CalibratedAt = input.UsedValue, input.Unit, input.ResetAt, &now
	p.Measurement = domain.QuotaMeasurementUnknown
	if p.UsedValue != nil {
		p.Measurement = domain.QuotaMeasurementCalibrated
	}
	if err := ValidateNewQuotaPool(p); err != nil {
		return p, domain.UsageRecord{}, err
	}
	p.Version++
	usage := domain.UsageRecord{
		PoolID: p.ID, Kind: domain.UsageRecordKindCalibration, Amount: input.UsedValue,
		Unit: p.Unit, Evidence: input.Evidence, CreatedAt: now,
	}
	return p, usage, nil
}
