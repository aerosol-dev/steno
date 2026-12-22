//go:build !linux && !windows

package meetingdetect

import "context"

func probe(context.Context) Snapshot { return Snapshot{} }
