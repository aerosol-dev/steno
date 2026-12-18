//go:build !linux

package audio

import "context"

func init() {
	DefaultSystemSource = defaultSystemSourceOther
	SystemSources = systemSourcesOther
}

func defaultSystemSourceOther(context.Context) (string, error) {
	return "", ErrUnsupportedSystemAudio
}

func systemSourcesOther(context.Context) ([]SystemSource, error) {
	return nil, ErrUnsupportedSystemAudio
}
