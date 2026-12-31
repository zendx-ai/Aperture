//go:build !darwin || !cgo

package browser

import "context"

func processFootprintMB(context.Context, []int) *float64 { return nil }
