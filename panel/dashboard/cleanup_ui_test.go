package main

import (
	"os"
	"strings"
	"testing"
)

func TestCleanupUIHasBulletWarningAndStyles(t *testing.T) {
	html, err := os.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`id="summarizeBullets"`,
		`id="bulletWarning"`,
		`class="warning"`,
		"Rewrites dictation into a short bullet summary",
		"May drop details or change wording",
		`id="providerSelect"`,
		`id="editProvider"`,
		`id="providerEditor"`,
		`id="providerName"`,
		`id="providerPresetSelect"`,
		`id="providerPresetHint"`,
		`id="cfGatewayId"`,
	} {
		if !strings.Contains(string(html), want) {
			t.Fatalf("cleanup UI missing %q", want)
		}
	}
	js, err := os.ReadFile("frontend/dist/main.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"value: 'super_casual'", "summarizeBullets", "cleanupStyleSelect.getValue(), $('summarizeBullets').checked", "+ Add provider...", "providerName: providerName", "return [url, model, key].filter(Boolean).join(', ')"} {
		if !strings.Contains(string(js), want) {
			t.Fatalf("cleanup UI script missing %q", want)
		}
	}
	if strings.Contains(string(js), " · ") {
		t.Fatal("dashboard UI script still uses middle-dot separators")
	}
	if strings.Contains(string(html), "Hand edits are honored") {
		t.Fatal("settings subtitle still mentions hand edits")
	}
}
