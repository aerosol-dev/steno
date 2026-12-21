//go:build !linux && !windows

package audio

import "context"

func init() {
	DefaultSystemSource = defaultSystemSourceOther
	SystemSources = systemSourcesOther
	MicrophoneSources = microphoneSourcesOther
}

func defaultSystemSourceOther(context.Context) (string, error) {
	return "", ErrUnsupportedSystemAudio
}

func systemSourcesOther(context.Context) ([]SystemSource, error) {
	return nil, ErrUnsupportedSystemAudio
}

func microphoneSourcesOther(context.Context) ([]MicrophoneSource, error) {
	return nil, ErrUnsupportedSystemAudio
}
