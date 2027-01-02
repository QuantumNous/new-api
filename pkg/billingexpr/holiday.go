package billingexpr

import (
	_ "embed"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// The web simulator imports the same snapshot. Only published days off are
// listed. Weekend rules and makeup workdays belong to the pricing expression.
//
//go:embed holiday-cn.json
var chinaCalendarJSON []byte

var chinaCalendar struct {
	Years map[int][]string `json:"years"`
}
var missingCalendarWarning sync.Once
var shanghai *time.Location

func init() {
	if err := common.Unmarshal(chinaCalendarJSON, &chinaCalendar); err != nil {
		panic(err)
	}
	var err error
	shanghai, err = time.LoadLocation("Asia/Shanghai")
	if err != nil {
		// Minimal deployments without zoneinfo still need the Beijing date.
		shanghai = time.FixedZone("Asia/Shanghai", 8*60*60)
	}
}

func chinaHoliday(now time.Time) bool {
	local := now.In(shanghai)
	days, ok := chinaCalendar.Years[local.Year()]
	if !ok {
		missingCalendarWarning.Do(func() {
			common.SysLog(common.LogText("No Chinese holiday calendar for %d. Billing treats holiday(CN) as false.", local.Year()))
		})
		return false
	}
	_, found := slices.BinarySearch(days, local.Format(time.DateOnly))
	return found
}
