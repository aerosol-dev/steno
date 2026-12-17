package cli

import "testing"

func TestBuildArgs(t *testing.T) {
	tests := []struct {
		name    string
		command string
		file    string
		want    []string
		wantErr bool
	}{
		{"default hyprwhspr", "hyprwhspr transcribe {{.file}}", "/tmp/a.wav",
			[]string{"hyprwhspr", "transcribe", "/tmp/a.wav"}, false},
		{"file mid-args", "whisper-cli -m model.bin -f {{.file}} -l en", "/tmp/b.wav",
			[]string{"whisper-cli", "-m", "model.bin", "-f", "/tmp/b.wav", "-l", "en"}, false},
		{"missing placeholder", "hyprwhspr transcribe", "/tmp/c.wav", nil, true},
		{"empty command", "", "/tmp/d.wav", nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildArgs(tc.command, tc.file)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("want error, got args %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("args = %v, want %v", got, tc.want)
			}
			for i, a := range tc.want {
				if got[i] != a {
					t.Errorf("args[%d] = %q, want %q", i, got[i], a)
				}
			}
		})
	}
}

func TestFilterOutput(t *testing.T) {
	in := "Configuration loaded from /home/x/config.json\nhello world\n\nsecond line\n"
	want := "hello world\nsecond line"
	if got := filterOutput(in); got != want {
		t.Errorf("filterOutput = %q, want %q", got, want)
	}
}
