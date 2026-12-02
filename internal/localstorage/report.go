package localstorage

import "time"

type Report struct {
	Root         string    `json:"root"`
	MeasuredAt   time.Time `json:"measured_at"`
	Bytes        int64     `json:"allocated_bytes"`
	LimitGiB     float64   `json:"limit_gib"`
	ExceedsLimit bool      `json:"exceeds_limit"`
	Complete     bool      `json:"complete"`
	Errors       []string  `json:"errors"`
	Entries      []Entry   `json:"entries"`
}

type Entry struct {
	Name            string   `json:"name"`
	Bytes           int64    `json:"allocated_bytes"`
	AgeDays         float64  `json:"age_days"`
	ReviewAfterDays int      `json:"review_after_days"`
	ReviewDue       bool     `json:"review_due"`
	Symlinks        []string `json:"symlinks"`
}
