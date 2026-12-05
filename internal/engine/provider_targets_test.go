package engine

import (
	"strings"
	"testing"
)

// buildProviderTargets must expose a url → logical-name entry for EVERY url it
// produces. That map is what the tracer logs as `provider` (I2); a gap would
// silently degrade the field to "unknown".
//
// A zero-value Pipeline is enough here: buildProviderTargets reads only
// Model.Preferred / Model.Fallbacks for the payload, and an empty model ID
// still marshals. No config, no network, no env vars needed.

func TestBuildProviderTargets_ProvidersMapCoversEveryURL(t *testing.T) {
	names := []string{"omniroute", "openrouter"}
	bases := []string{"http://localhost:20128/", "https://openrouter.ai/api"}

	tg, err := buildProviderTargets(names, bases, &Pipeline{Name: "news_blog"}, "prompt", 0.4)
	if err != nil {
		t.Fatalf("buildProviderTargets: %v", err)
	}

	if len(tg.URLs) != len(names) {
		t.Fatalf("URLs = %d, want %d", len(tg.URLs), len(names))
	}
	if len(tg.Providers) != len(tg.URLs) {
		t.Fatalf("Providers has %d entries for %d URLs", len(tg.Providers), len(tg.URLs))
	}

	for i, u := range tg.URLs {
		got, ok := tg.Providers[u]
		if !ok {
			t.Errorf("no provider name for url %q", u)
			continue
		}
		if got != names[i] {
			t.Errorf("url %q mapped to %q, want %q", u, got, names[i])
		}
		if strings.Contains(got, "://") {
			t.Errorf("provider name must be logical, got a URL: %q", got)
		}
	}
}

func TestBuildProviderTargets_PerProviderAPIStyle(t *testing.T) {
	names := []string{"omniroute", "openrouter"}
	bases := []string{"http://localhost:20128", "https://openrouter.ai/api"}

	tg, err := buildProviderTargets(names, bases, &Pipeline{Name: "p"}, "prompt", 0.1)
	if err != nil {
		t.Fatalf("buildProviderTargets: %v", err)
	}

	// OmniRoute takes the legacy /completions shape; OpenRouter only exposes
	// /chat/completions. The Providers keys must match those exact URLs.
	legacy, chat := tg.URLs[0], tg.URLs[1]
	if !strings.HasSuffix(legacy, "/v1/completions") {
		t.Errorf("omniroute url = %q, want /v1/completions", legacy)
	}
	if !strings.HasSuffix(chat, "/v1/chat/completions") {
		t.Errorf("openrouter url = %q, want /v1/chat/completions", chat)
	}
	if tg.Providers[legacy] != "omniroute" || tg.Providers[chat] != "openrouter" {
		t.Errorf("provider mapping does not match the resolved paths: %v", tg.Providers)
	}
}

func TestBuildProviderTargets_TrailingSlashAndV1Normalisation(t *testing.T) {
	cases := []string{
		"http://localhost:20128",
		"http://localhost:20128/",
		"http://localhost:20128/v1",
		"http://localhost:20128/v1/",
	}
	for _, base := range cases {
		t.Run(base, func(t *testing.T) {
			tg, err := buildProviderTargets([]string{"omniroute"}, []string{base}, &Pipeline{Name: "p"}, "x", 0)
			if err != nil {
				t.Fatalf("buildProviderTargets(%q): %v", base, err)
			}
			u := tg.URLs[0]
			if strings.Contains(u, "//v1") || strings.Count(u, "/v1/") != 1 {
				t.Errorf("base %q produced a malformed url %q", base, u)
			}
			if tg.Providers[u] != "omniroute" {
				t.Errorf("base %q: provider map key does not match url %q", base, u)
			}
		})
	}
}

func TestBuildProviderTargets_LengthMismatchFails(t *testing.T) {
	_, err := buildProviderTargets(
		[]string{"omniroute", "openrouter"},
		[]string{"http://only-one"},
		&Pipeline{Name: "p"}, "x", 0,
	)
	if err == nil {
		t.Fatal("expected an error on names/baseUrls length mismatch")
	}
}

func TestProviderAPIStyle(t *testing.T) {
	if path, chat, err := providerAPIStyle("openrouter"); err != nil || path != "/chat/completions" || !chat {
		t.Errorf("openrouter → %q chat=%v err=%v", path, chat, err)
	}
	if path, chat, err := providerAPIStyle("OpenRouter"); err != nil || path != "/chat/completions" || !chat {
		t.Errorf("provider name must be case-insensitive, got %q (err=%v)", path, err)
	}
	if path, chat, err := providerAPIStyle("omniroute"); err != nil || path != "/completions" || chat {
		t.Errorf("omniroute → %q chat=%v err=%v", path, chat, err)
	}
}

// v1.132.0 (G1.2, I2): unknown provider names must fail CLOSED at target-build
// time. The legacy default silently gave chat-only providers (groq, together,
// mistral, ...) a /completions URL they do not serve. Known names keep their
// exact styles — the known subtests are the negative twin (G5.6).
func TestBuildProviderTargets_UnknownProviderFailsClosed(t *testing.T) {
	for _, name := range []string{"groq", "together", "mistral", "GROQ", "openrouterr"} {
		t.Run("unknown_"+name, func(t *testing.T) {
			_, err := buildProviderTargets([]string{name}, []string{"http://localhost:1"}, &Pipeline{Name: "p"}, "x", 0)
			if err == nil {
				t.Fatalf("provider %q: want explicit error, got fail-open legacy target", name)
			}
			if !strings.Contains(err.Error(), name) {
				t.Errorf("error must name logical provider %q (I2), got: %v", name, err)
			}
		})
	}
	for _, name := range []string{"omniroute", "openrouter", "OpenRouter"} {
		t.Run("known_"+name, func(t *testing.T) {
			tg, err := buildProviderTargets([]string{name}, []string{"http://localhost:1"}, &Pipeline{Name: "p"}, "x", 0)
			if err != nil {
				t.Fatalf("known provider %q must still resolve: %v", name, err)
			}
			if len(tg.URLs) != 1 || tg.Providers[tg.URLs[0]] != name {
				t.Fatalf("known provider %q: bad targets %+v", name, tg)
			}
		})
	}
}
