package board

import (
	"strconv"
	"time"
)

// The values of config.Display.TimeMode and MinuteUnit that change the text.
const (
	timeModeClock  = "departure_time"
	minuteUnitNone = "none"
)

// minutesUntil returns the whole minutes from now until departure, rounded
// up and never negative, so that a countdown shows "1 min" until the minute
// has really passed.
func minutesUntil(departure, now time.Time) int {
	remaining := departure.Sub(now)
	if remaining <= 0 {
		return 0
	}
	return int((remaining + time.Minute - 1) / time.Minute)
}

// displayTime returns the text that every display shows for a departure:
// "AUS" if it is cancelled, the clock time in the clock mode, and otherwise
// a countdown in the configured unit, with "sofort" for less than a minute.
func displayTime(departure, now time.Time, timeMode, minuteUnit string, cancelled bool) string {
	if cancelled {
		return "AUS"
	}
	if timeMode == timeModeClock {
		return departure.Format("15:04")
	}
	minutes := minutesUntil(departure, now)
	switch {
	case minutes == 0:
		return "sofort"
	case minuteUnit == minuteUnitNone:
		return strconv.Itoa(minutes)
	}
	return strconv.Itoa(minutes) + " " + minuteUnit
}
