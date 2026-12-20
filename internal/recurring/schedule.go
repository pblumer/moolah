package recurring

import (
	"time"

	"github.com/pblumer/moolah/internal/ledger"
)

// Intervals are the possible ones, in months.
var Intervals = []int{1, 2, 3, 6, 12}

// Schedule repeats a day after a number of months. A day that a month does not
// have becomes its last one.
type Schedule struct {
	Interval int
	// Due is any day on which the payment is or was due.
	Due ledger.Date
}

// Between lists the days on which the payment is due, including both limits.
func (s Schedule) Between(from, to ledger.Date) (out []ledger.Date) {
	r, first, last := s.rhythm(), read(from).number, read(to).number
	step, _ := r.nearest(read(from))
	for step--; ; step++ {
		switch day := r.at(step); {
		case day > last:
			return out
		case day >= first:
			out = append(out, ledger.Date(time.Unix(int64(day)*secondsPerDay, 0).UTC().Format(time.DateOnly)))
		}
	}
}

const secondsPerDay = 24 * 60 * 60

// date is a day that was read once, because detection compares many.
type date struct {
	number int // days since 1970
	months int // since the year 0
	day    int // of the month
}

// read expects a day that was checked before.
func read(d ledger.Date) date {
	t, err := time.Parse(time.DateOnly, string(d))
	if err != nil {
		return date{}
	}
	return date{int(t.Unix() / secondsPerDay), t.Year()*12 + int(t.Month()) - 1, t.Day()}
}

// rhythm is a schedule for calculating.
type rhythm struct {
	interval int
	due      date
}

func (s Schedule) rhythm() rhythm { return rhythm{s.Interval, read(s.Due)} }

// at returns the day a number of steps after the one that is due, or before it.
func (r rhythm) at(step int) int {
	months := r.due.months + step*r.interval
	number := func(months int) int {
		return int(time.Date(months/12, time.Month(months%12+1), 1, 0, 0, 0, 0, time.UTC).Unix() / secondsPerDay)
	}
	first := number(months)
	if r.due.day > 28 {
		return first + min(r.due.day, number(months+1)-first) - 1
	}
	return first + r.due.day - 1
}

// nearest returns the step closest to a day, and how many days it is away.
func (r rhythm) nearest(day date) (step, away int) {
	guess := (day.months - r.due.months) / r.interval
	away = -1
	for at := guess - 1; at <= guess+1; at++ {
		distance := day.number - r.at(at)
		if distance < 0 {
			distance = -distance
		}
		if away < 0 || distance < away {
			step, away = at, distance
		}
	}
	return step, away
}
