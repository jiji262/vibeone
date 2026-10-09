package pricing

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"
)

const (
	// 原表的价格是「美元/token」的 JSON 数字;字面量过长或指数过大一律视为非法,
	// 免得 big.Rat 为 1e999999999 这类值分配巨量内存。
	maxCostLiteralBytes = 40
	maxCostExponent     = 30
	nanoUSDPerUSD       = 1_000_000_000
	nanoPerMTokUSD      = 1_000 // 1 USD/MTok = 1000 nano-USD/token
	rateDecimalPlaces   = 3
)

var jsonNull = []byte("null")

// costField 读取一个价格字段:缺失或 null 返回 (nil, true),出现但非法返回 (nil, false)。
func costField(fields map[string]json.RawMessage, name string) (*big.Rat, bool) {
	raw, found := fields[name]
	trimmed := bytes.TrimSpace(raw)
	if !found || bytes.Equal(trimmed, jsonNull) {
		return nil, true
	}
	return parseCostLiteral(string(trimmed))
}

func costRate(fields map[string]json.RawMessage, name string) *big.Rat {
	rate, _ := costField(fields, name)
	return rate
}

func hasInvalidCost(fields map[string]json.RawMessage) bool {
	for _, name := range communityCostFields {
		if _, ok := costField(fields, name); !ok {
			return true
		}
	}
	return false
}

// parseCostLiteral 按十进制字面量精确解析,不经 float64,避免 .5 边界被二进制误差带偏。
func parseCostLiteral(text string) (*big.Rat, bool) {
	if text == "" || len(text) > maxCostLiteralBytes || !numberStart(text[0]) || !exponentInRange(text) {
		return nil, false
	}
	value, ok := new(big.Rat).SetString(text)
	if !ok || value.Sign() < 0 {
		return nil, false
	}
	return value, true
}

func numberStart(first byte) bool {
	return first == '-' || (first >= '0' && first <= '9')
}

func exponentInRange(text string) bool {
	index := strings.IndexAny(text, "eE")
	if index < 0 {
		return true
	}
	exponent, err := strconv.Atoi(text[index+1:])
	return err == nil && exponent >= -maxCostExponent && exponent <= maxCostExponent
}

// mtokRate 把「美元/token」四舍五入到引擎精度(nano-USD/token),再写成 USD/MTok 字符串。
func mtokRate(perToken *big.Rat) (string, bool) {
	nano, ok := roundedRatInt64(new(big.Rat).Mul(perToken, big.NewRat(nanoUSDPerUSD, 1)))
	if !ok {
		return "", false
	}
	return decimalText(big.NewRat(nano, nanoPerMTokUSD), rateDecimalPlaces), true
}

// decimalText 输出最短的十进制写法(去掉末尾 0),与精选表的 "6.25"、"2" 同一形态。
func decimalText(value *big.Rat, places int) string {
	text := value.FloatString(places)
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}
