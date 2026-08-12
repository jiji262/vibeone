package pricing

import (
	"fmt"
	"math/big"
)

func toolUsagePriced(rate *string, calls int64) bool {
	return calls == 0 || rate != nil
}

func parseNanoToolRate(value string) (int64, error) {
	rate, ok := new(big.Rat).SetString(value)
	if !ok || rate.Sign() < 0 {
		return 0, fmt.Errorf("invalid USD/call rate %q", value)
	}
	rate.Mul(rate, big.NewRat(1_000_000_000, 1))
	if rate.Denom().Cmp(big.NewInt(1)) != 0 || !rate.Num().IsInt64() {
		return 0, fmt.Errorf("tool rate %q exceeds nano-USD precision", value)
	}
	return rate.Num().Int64(), nil
}

func addToolFeeNano(base, calls int64, rawRate *string) (int64, bool) {
	fee, ok := toolFeeRat(calls, rawRate)
	if !ok {
		return 0, false
	}
	total := new(big.Rat).Add(new(big.Rat).SetInt64(base), fee)
	return roundedRatInt64(total)
}

func toolFeeRat(calls int64, rawRate *string) (*big.Rat, bool) {
	if calls == 0 {
		return new(big.Rat), true
	}
	if rawRate == nil {
		return nil, false
	}
	rate, err := parseNanoToolRate(*rawRate)
	if err != nil {
		return nil, false
	}
	return new(big.Rat).Mul(new(big.Rat).SetInt64(calls), new(big.Rat).SetInt64(rate)), true
}
