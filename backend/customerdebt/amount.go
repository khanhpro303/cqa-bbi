package customerdebt

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// Amount represents hundredths of the report currency and encodes as a JSON
// number in that currency. Aggregation therefore avoids binary float rounding.
type Amount int64

// XLSX represents no more than 15 significant decimal digits.
const maxAmount Amount = 999_999_999_999_999

var errAmountRange = errors.New("Số tiền Cloudify vượt phạm vi hoặc có độ chính xác không được hỗ trợ.")
var decimalAmount = regexp.MustCompile(`^-?\d+(?:\.\d+)?(?:[eE][+-]?\d{1,2})?$`)

func (amount Amount) Float64() float64 {
	return float64(amount) / 100
}

func (amount Amount) MarshalJSON() ([]byte, error) {
	sign := ""
	if amount < 0 {
		sign = "-"
		amount = -amount
	}
	return fmt.Appendf(nil, "%s%d.%02d", sign, amount/100, amount%100), nil
}

func (amount *Amount) UnmarshalJSON(data []byte) error {
	raw := string(data)
	if strings.HasPrefix(raw, "\"") {
		if err := json.Unmarshal(data, &raw); err != nil {
			return err
		}
		raw = strings.TrimSpace(raw)
	}
	if len(raw) > 40 || !decimalAmount.MatchString(raw) {
		return errAmountRange
	}
	value, ok := new(big.Rat).SetString(raw)
	if !ok {
		return errAmountRange
	}
	value.Mul(value, big.NewRat(100, 1))
	if !value.IsInt() || !value.Num().IsInt64() {
		return errAmountRange
	}
	cents := Amount(value.Num().Int64())
	if cents < -maxAmount || cents > maxAmount {
		return errAmountRange
	}
	*amount = cents
	return nil
}

func (amount Amount) display() string {
	value := fmt.Sprintf("%d", amount/100)
	for at := len(value) - 3; at > 0; at -= 3 {
		value = value[:at] + "." + value[at:]
	}
	if amount%100 != 0 {
		value += fmt.Sprintf(",%02d", amount%100)
	}
	return value
}
