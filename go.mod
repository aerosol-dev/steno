module steno

go 1.24

require github.com/ggerganov/whisper.cpp/bindings/go v0.0.0-20261211114348-c331e9ca30b5

require (
	github.com/godbus/dbus/v5 v5.2.4 // indirect
	golang.org/x/sys v0.27.0 // indirect
)

replace github.com/ggerganov/whisper.cpp/bindings/go => ./third_party/whisper.cpp/bindings/go
