package accounting_test

import "time"

// at is a pointer to the time, for the optional dates of an input.
func at(t time.Time) *time.Time { return &t }
