package config

import "testing"

// TestConfigDefaults_Output verifies that Defaults() returns the correct
// default values for the Output section (Easy Mode configuration).
//
// Validates: Requirements 9.2
func TestConfigDefaults_Output(t *testing.T) {
	cfg := Defaults()

	if cfg.Output.Easy != false {
		t.Errorf("Output.Easy: got %v, want false", cfg.Output.Easy)
	}
	if cfg.Output.Lang != "ko" {
		t.Errorf("Output.Lang: got %q, want %q", cfg.Output.Lang, "ko")
	}
	if cfg.Output.Emoji != true {
		t.Errorf("Output.Emoji: got %v, want true", cfg.Output.Emoji)
	}
	if cfg.Output.Hints != "verbose" {
		t.Errorf("Output.Hints: got %q, want %q", cfg.Output.Hints, "verbose")
	}
}

func TestConfigDefaults_AIAssist(t *testing.T) {
	cfg := Defaults()

	if cfg.AI.Assist.Mode != "off" {
		t.Errorf("AI.Assist.Mode: got %q, want %q", cfg.AI.Assist.Mode, "off")
	}
	if cfg.AI.Assist.Status != true {
		t.Errorf("AI.Assist.Status: got %v, want true", cfg.AI.Assist.Status)
	}
	if cfg.AI.Assist.IncludeDiff != false {
		t.Errorf("AI.Assist.IncludeDiff: got %v, want false", cfg.AI.Assist.IncludeDiff)
	}
}

func TestSecretsConfig(t *testing.T) {
	s := Defaults().Secrets
	if !s.ScanBesideGitleaks {
		t.Error("the scan beside gitleaks is on by default")
	}
	s.DisableRules = []string{" gk-generic-password ", "github-pat"}
	if !s.Disabled("gk-generic-password") || !s.Disabled("github-pat") || s.Disabled("gk-url-credential") {
		t.Errorf("Disabled does not follow %q", s.DisableRules)
	}
}
