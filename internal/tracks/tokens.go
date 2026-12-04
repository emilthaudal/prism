package tracks

import (
	"bufio"
	"encoding/json"
	"os"
	"time"

	"github.com/emilthaudal/prism/internal/deskui"
)

const (
	// factoryReserve is the share of the seven-day window kept for focus work, in percent.
	factoryReserve = 30.0
	// factoryFiveHourMax is the five-hour usage, in percent, at or over which the factory takes no new work.
	factoryFiveHourMax = 70.0
)

// transcriptSpent is the tokens session id's transcript shows spent: input, output and cache, summed
// over its model calls. A call that the transcript repeats (one record per content block) counts once.
func transcriptSpent(id string) int {
	files := newestFirst(id + ".jsonl")
	if len(files) == 0 {
		return 0
	}
	f, err := os.Open(files[0])
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), transcriptMaxLine)
	seen := map[string]bool{}
	total := 0
	for sc.Scan() {
		var rec struct {
			Type    string `json:"type"`
			Message struct {
				ID    string `json:"id"`
				Usage *struct {
					callUsage
					Output int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil || rec.Type != "assistant" || rec.Message.Usage == nil || seen[rec.Message.ID] && rec.Message.ID != "" {
			continue
		}
		seen[rec.Message.ID] = true
		total += rec.Message.Usage.context() + rec.Message.Usage.Output
	}
	return total
}

// factoryShare is what the factory may spend of the seven-day window today, in percent: what is left
// after the focus reserve, divided by the work days (Mon-Fri) from today to the window's reset. It is
// recomputed from usage.json, and 0 when the usage is unknown or nothing is left.
func factoryShare(u *deskui.Usage, now time.Time, reserve float64) float64 {
	if u == nil || u.SevenDay == nil {
		return 0
	}
	end := now.AddDate(0, 0, 7)
	if r := u.SevenDay.ResetsAt; r != nil && r.After(now) {
		end = *r
	}
	days := 0
	for day := now; day.Before(end); day = day.AddDate(0, 0, 1) {
		if wd := day.Weekday(); wd != time.Saturday && wd != time.Sunday {
			days++
		}
	}
	left := 100 - u.SevenDay.UsedPercentage - reserve
	if days == 0 || left <= 0 {
		return 0
	}
	return left / float64(days)
}

// factoryUnderPace is whether intake may pick up work: the factory has a share left today and the
// five-hour window is under factoryFiveHourMax.
func factoryUnderPace(u *deskui.Usage, now time.Time, reserve float64) bool {
	return factoryShare(u, now, reserve) > 0 && u.FiveHour != nil && u.FiveHour.UsedPercentage < factoryFiveHourMax
}
