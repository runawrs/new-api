package price_expression

import "time"

// Beijing has no seasonal offset in the covered years. The calendar is local:
// no network calls or server-local timezone assumptions on the charge path.
var beijing = time.FixedZone("Asia/Shanghai", 8*60*60)

// Inclusive MMDD intervals, including the days off adjoining holidays.
// https://www.gov.cn/zhengce/zhengceku/202511/content_7047091.htm
// https://www.gov.cn/zhengce/content/202611/content_7085101.htm
var chinaDaysOff = map[int][][2]int{
	2026: {{101, 103}, {215, 223}, {404, 406}, {501, 505}, {619, 621}, {925, 927}, {1001, 1007}},
	2027: {{101, 103}, {205, 213}, {403, 405}, {501, 505}, {609, 609}, {915, 915}, {1001, 1007}},
}

// DeepSeek's tariff excludes every weekend, even make-up workdays.
// https://api-docs.deepseek.com/zh-cn/quick_start/pricing/
func deepSeekPeak(at time.Time) (peak, calendarKnown bool) {
	local := at.In(beijing)
	intervals, known := chinaDaysOff[local.Year()]
	if !known || local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false, known
	}
	date := int(local.Month())*100 + local.Day()
	for _, interval := range intervals {
		if date >= interval[0] && date <= interval[1] {
			return false, true
		}
	}
	h := local.Hour()
	return (h >= 9 && h < 12) || (h >= 14 && h < 18), true
}
