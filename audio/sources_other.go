//go:build !linux

package audio

import "context"

func init() { DefaultSystemSource = defaultSystemSourceOther }

func defaultSystemSourceOther(context.Context) (string, error) {
	return "", ErrUnsupportedSystemAudio
}
