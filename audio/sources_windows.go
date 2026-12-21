//go:build windows

package audio

import (
	"context"
	"sort"
	"strings"

	"github.com/moutend/go-wca/pkg/wca"
)

func init() {
	DefaultSystemSource = defaultSystemSourceWindows
	SystemSources = systemSourcesWindows
	MicrophoneSources = microphoneSourcesWindows
}

func defaultSystemSourceWindows(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id, err := defaultEndpointID(uint32(wca.ERender))
	if err != nil {
		return "", err
	}
	return loopbackPrefix + id, nil
}

func microphoneSourcesWindows(ctx context.Context) ([]MicrophoneSource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	eps, err := enumerateEndpoints(uint32(wca.ECapture))
	if err != nil {
		return nil, err
	}
	sort.SliceStable(eps, func(i, j int) bool {
		if eps[i].isDefault != eps[j].isDefault {
			return eps[i].isDefault
		}
		return strings.ToLower(eps[i].label) < strings.ToLower(eps[j].label)
	})
	out := make([]MicrophoneSource, 0, len(eps))
	for _, ep := range eps {
		out = append(out, MicrophoneSource{ID: ep.id, Label: ep.label, Default: ep.isDefault})
	}
	return out, nil
}

func systemSourcesWindows(ctx context.Context) ([]SystemSource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	eps, err := enumerateEndpoints(uint32(wca.ERender))
	if err != nil {
		return nil, err
	}
	sort.SliceStable(eps, func(i, j int) bool {
		if eps[i].isDefault != eps[j].isDefault {
			return eps[i].isDefault
		}
		return strings.ToLower(eps[i].label) < strings.ToLower(eps[j].label)
	})
	out := make([]SystemSource, 0, len(eps))
	for _, ep := range eps {
		out = append(out, SystemSource{ID: loopbackPrefix + ep.id, Label: ep.label, Default: ep.isDefault})
	}
	return out, nil
}
