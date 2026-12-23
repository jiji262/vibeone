package usage

import (
	"fmt"
	"time"
)

// 年度回顾只接受这个范围内的年份;更早不会有本机记录,更晚是前端传错。
const (
	MinAnnualYear = 2000
	MaxAnnualYear = 2100
)

// 年度汇总里定长数组的长度。
const (
	AnnualMonths   = 12
	AnnualWeekdays = 7
	AnnualHours    = 24
)

// AnnualSummaryQuery 是年度回顾的查询:只有年份与时区,没有工具、项目之类的筛选。
type AnnualSummaryQuery struct {
	Year     int    `json:"year"`
	Timezone string `json:"timezone"`
}

// Filter 把年份换成当地 1 月 1 日零点起、次年 1 月 1 日零点止的查询范围。
func (query AnnualSummaryQuery) Filter() (DashboardFilter, error) {
	if query.Year < MinAnnualYear || query.Year > MaxAnnualYear {
		return DashboardFilter{}, fmt.Errorf("annual summary year %d is out of range", query.Year)
	}
	if query.Timezone == "" {
		return DashboardFilter{}, fmt.Errorf("annual summary requires a timezone")
	}
	location, err := time.LoadLocation(query.Timezone)
	if err != nil {
		return DashboardFilter{}, fmt.Errorf("invalid annual summary timezone: %w", err)
	}
	filter := DashboardFilter{
		FromUTC:  time.Date(query.Year, time.January, 1, 0, 0, 0, 0, location).UTC(),
		ToUTC:    time.Date(query.Year+1, time.January, 1, 0, 0, 0, 0, location).UTC(),
		Timezone: query.Timezone, PricingMode: PricingModeSnapshot,
	}
	return filter, ValidateDashboardFilter(filter)
}

// AnnualTokens 是互不重叠的四个分量,相加等于总量:CacheWrite 含各时长的缓存写入,Output 含推理。
type AnnualTokens struct {
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Output     int64 `json:"output"`
}

// AnnualCost 是已定价调用的金额与覆盖。PricedCalls 小于 TotalCalls 时金额是下限;
// ApproximateMicroUSD 是其中按社区价估算的部分,已含在 KnownMicroUSD 里。
type AnnualCost struct {
	KnownMicroUSD       int64 `json:"knownMicroUsd"`
	ApproximateMicroUSD int64 `json:"approximateMicroUsd"`
	PricedCalls         int64 `json:"pricedCalls"`
	TotalCalls          int64 `json:"totalCalls"`
}

// AnnualDay 是一个有用量的本地日。
type AnnualDay struct {
	Date   string       `json:"date"` // 本地时区日,YYYY-MM-DD
	Calls  int64        `json:"calls"`
	Tokens AnnualTokens `json:"tokens"`
	Cost   AnnualCost   `json:"cost"`
}

// AnnualGroup 是一个模型或一个工具的全年合计;MonthlyTokens 固定 12 项,下标 0 是一月。
type AnnualGroup struct {
	Key           string       `json:"key"`
	Tokens        AnnualTokens `json:"tokens"`
	Cost          AnnualCost   `json:"cost"`
	MonthlyTokens []int64      `json:"monthlyTokens"`
}

// AnnualSummary 是一个本地年份的用量汇总。它会被做成可以发出去的报告,所以只放日期、数量、
// 模型名和工具名:不要往里加项目、终端、设备、路径或会话标识。
type AnnualSummary struct {
	Year     int         `json:"year"`
	Timezone string      `json:"timezone"`
	Days     []AnnualDay `json:"days"` // 日期升序,只含有用量的日子
	// WeekdayHours 是 7 行 24 列的 token 数,第 0 行是周一。
	WeekdayHours [][]int64     `json:"weekdayHours"`
	Models       []AnnualGroup `json:"models"` // token 从多到少
	Tools        []AnnualGroup `json:"tools"`  // token 从多到少
	// FirstYear 与 LastYear 是账本里最早、最近一次调用所在的本地年份;没有记录时都是 0。
	FirstYear int `json:"firstYear"`
	LastYear  int `json:"lastYear"`
}
