package kit

import "testing"

func testEnv(vars map[string]string) (Env, *[]string) {
	secrets := &[]string{}
	return Env{getenv: envOf(vars), secrets: secrets}, secrets
}

func TestEnvGet(t *testing.T) {
	env, _ := testEnv(map[string]string{"SET": "  value  ", "BLANK": "   "})
	if got := env.Get("SET", "def"); got != "value" {
		t.Errorf("set: %q", got)
	}
	if got := env.Get("BLANK", "def"); got != "def" {
		t.Errorf("blank: %q", got)
	}
	if got := env.Get("UNSET", "def"); got != "def" {
		t.Errorf("unset: %q", got)
	}
}

func TestEnvSecretIsRememberedForRedaction(t *testing.T) {
	env, secrets := testEnv(map[string]string{"KEY": " s3cret \n"})
	got, err := env.Secret("KEY")
	if err != nil || got != "s3cret" {
		t.Fatalf("%q %v", got, err)
	}
	if len(*secrets) != 1 || (*secrets)[0] != "s3cret" {
		t.Fatalf("secrets: %v", *secrets)
	}
	if _, err := env.Secret("MISSING"); err == nil || err.Error() != "MISSING is required" {
		t.Fatalf("missing: %v", err)
	}
}

func TestEnvURL(t *testing.T) {
	env, _ := testEnv(map[string]string{
		"GOOD": "https://api.example.com/v1/", "NOSCHEME": "api.example.com", "FTP": "ftp://example.com",
		"LOGIN": "https://user:pw@example.com", "NOHOST": "https://", "BROKEN": "http://[::1",
	})
	if got, err := env.URL("GOOD", ""); err != nil || got != "https://api.example.com/v1" {
		t.Errorf("good: %q %v", got, err)
	}
	if got, err := env.URL("UNSET", "http://localhost:8080"); err != nil || got != "http://localhost:8080" {
		t.Errorf("default: %q %v", got, err)
	}
	for _, name := range []string{"NOSCHEME", "FTP", "LOGIN", "NOHOST", "BROKEN"} {
		if _, err := env.URL(name, ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
