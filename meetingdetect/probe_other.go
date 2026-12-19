//go:build !linux

package meetingdetect

import "context"

func probe(context.Context) Snapshot { return Snapshot{} }
