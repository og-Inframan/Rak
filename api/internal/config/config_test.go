package config

import (
	"errors"
	"strings"
	"testing"
)

func env(m map[string]string) Getenv { return func(k string) string { return m[k] } }

func apiEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":               "postgres://rak@db/rak",
		"PLANNER_URL":                "http://planner-v3-00001.rak.svc.cluster.local/",
		"RAK_PUBLIC_URL":             "https://rak.example/",
		"GOOGLE_CLIENT_ID":           "client.apps.googleusercontent.com",
		"GOOGLE_CLIENT_SECRET":       "shh",
		"RAK_SESSION_SECRET":         strings.Repeat("s", 40),
		"INFRAMAN_URL":               "https://inframan-802407c6.console.inframan.cloud/api",
		"INFRAMAN_INSTANCE_ID":       "802407c6-0000",
		"RAK_INFRASTRUCTURE_ID":      "infra-prod",
		"RAK_GITHUB_ORG":             "rak-apps",
		"RAK_GITHUB_APP_ID":          "12345",
		"RAK_GITHUB_INSTALLATION_ID": "678",
		"RAK_GITHUB_APP_PRIVATE_KEY": `-----BEGIN RSA PRIVATE KEY-----\nMIIB\n-----END RSA PRIVATE KEY-----\n`,
	}
}

func TestTheAPIsSettings(t *testing.T) {
	c, err := LoadAPI(env(apiEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || c.MaxApps != 5 || c.DevLogin || !c.GoogleEnabled() {
		t.Fatalf("defaults: %+v", c)
	}
	if c.PublicURL != "https://rak.example" || c.PlannerURL != "http://planner-v3-00001.rak.svc.cluster.local" {
		t.Fatalf("addresses keep no trailing slash: %q %q", c.PublicURL, c.PlannerURL)
	}
	if !c.EngineReady() || c.GitHub.AppID != 12345 || c.GitHub.InstallationID != 678 || c.Inframan.InfrastructureID != "infra-prod" {
		t.Fatalf("the orchestrator's: %+v %v", c.GitHub, c.EngineProblems)
	}
	if !strings.Contains(string(c.GitHub.PrivateKeyPEM), "KEY-----\nMIIB\n") {
		t.Fatalf("a one-line key's \\n become line breaks: %q", c.GitHub.PrivateKeyPEM)
	}
	if c.SignInWarning() != nil {
		t.Fatal("Google is on")
	}
	if c.KitPublicURL != DefaultKitPublicURL {
		t.Fatalf("RAK Kit is %q by default", c.KitPublicURL)
	}
}

func TestRAKKitsAddress(t *testing.T) {
	m := apiEnv()
	m["KIT_PUBLIC_URL"] = "https://kit.example/"
	c, err := LoadAPI(env(m))
	if err != nil || c.KitPublicURL != "https://kit.example" {
		t.Fatalf("KIT_PUBLIC_URL read as %q, %v", c.KitPublicURL, err)
	}
	for _, bad := range []string{"http://kit.example", "https://kit.example/v1", "kit.example"} {
		m["KIT_PUBLIC_URL"] = bad
		if _, err := LoadAPI(env(m)); err == nil || !strings.Contains(err.Error(), "KIT_PUBLIC_URL") {
			t.Errorf("KIT_PUBLIC_URL %q: %v", bad, err)
		}
	}
}

func TestWhatStopsTheAPI(t *testing.T) {
	for name, tc := range map[string]struct {
		set  map[string]string
		says string
	}{
		"no database":               {map[string]string{"DATABASE_URL": ""}, "DATABASE_URL is not set"},
		"no planner":                {map[string]string{"PLANNER_URL": ""}, "PLANNER_URL is not set"},
		"a planner of nowhere":      {map[string]string{"PLANNER_URL": "planner:8080"}, "PLANNER_URL is"},
		"an address over http":      {map[string]string{"RAK_PUBLIC_URL": "http://rak.example"}, "must be https"},
		"an address with a path":    {map[string]string{"RAK_PUBLIC_URL": "https://rak.example/app"}, "no path"},
		"half a Google client":      {map[string]string{"GOOGLE_CLIENT_SECRET": ""}, "needs both"},
		"no session secret":         {map[string]string{"RAK_SESSION_SECRET": ""}, "RAK_SESSION_SECRET is not set"},
		"a short session secret":    {map[string]string{"RAK_SESSION_SECRET": "short"}, "32 at least"},
		"dev login of maybe":        {map[string]string{"RAK_DEV_LOGIN": "maybe"}, "true or false"},
		"steps in one run of maybe": {map[string]string{"RAK_STEPS_IN_ONE_RUN": "maybe"}, "true or false"},
		"no projects":               {map[string]string{"RAK_MAX_PROJECTS": "0"}, "1 or more"},
		"a port of words":           {map[string]string{"PORT": "eighty"}, "port number"},
	} {
		t.Run(name, func(t *testing.T) {
			m := apiEnv()
			for k, v := range tc.set {
				m[k] = v
			}
			_, err := LoadAPI(env(m))
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("got %v, want it to say %q", err, tc.says)
			}
			var p Problems
			if !errors.As(err, &p) {
				t.Fatal("not Problems")
			}
		})
	}
}

func TestEveryProblemIsSaidAtOnce(t *testing.T) {
	_, err := LoadAPI(env(map[string]string{"PORT": "x"}))
	var p Problems
	if !errors.As(err, &p) || len(p) < 4 {
		t.Fatalf("problems %v", err)
	}
}

func TestTheOrchestratorsSettingsNeverStopTheAPI(t *testing.T) {
	m := apiEnv()
	delete(m, "INFRAMAN_URL")
	m["RAK_GITHUB_APP_ID"] = "twelve"
	m["RAK_GITHUB_APP_PRIVATE_KEY"] = "not a key"
	c, err := LoadAPI(env(m))
	if err != nil {
		t.Fatalf("the web API is stopped by the orchestrator's settings: %v", err)
	}
	if c.EngineReady() || len(c.EngineProblems) != 3 {
		t.Fatalf("problems %v", c.EngineProblems)
	}
	for _, want := range []string{"INFRAMAN_URL", "RAK_GITHUB_APP_ID", "RAK_GITHUB_APP_PRIVATE_KEY"} {
		if !strings.Contains(strings.Join(c.EngineProblems, "|"), want) {
			t.Errorf("no word of %s in %v", want, c.EngineProblems)
		}
	}
}

func TestDevelopmentWithoutGoogle(t *testing.T) {
	m := map[string]string{
		"DATABASE_URL": "postgres://localhost/rak", "PLANNER_URL": "http://localhost:9000",
		"RAK_PUBLIC_URL": "http://localhost:5173", "RAK_DEV_LOGIN": "true", "INFRAMAN_TOKEN": "tok",
	}
	c, err := LoadAPI(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if !c.DevLogin || c.GoogleEnabled() || c.SessionSecret != nil || c.SignInWarning() != nil {
		t.Fatalf("development: %+v", c)
	}
	if !strings.Contains(strings.Join(c.EngineProblems, "|"), "RAK_SESSION_SECRET is not set: each app's RAK Kit key") {
		t.Fatalf("the orchestrator would make apps' keys of no secret: %v", c.EngineProblems)
	}
	delete(m, "RAK_DEV_LOGIN")
	c, _ = LoadAPI(env(m))
	if !errors.Is(c.SignInWarning(), ErrNoSignIn) {
		t.Fatal("no one could sign in, and nothing says so")
	}
}

func TestTheMCPServersSettings(t *testing.T) {
	c, err := LoadMCP(env(map[string]string{"DATABASE_URL": "postgres://db/rak", "RAK_MCP_TOKEN": strings.Repeat("t", 40), "PORT": "9090"}))
	if err != nil || c.Port != 9090 || len(c.MCPToken) != 40 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := LoadMCP(env(map[string]string{"DATABASE_URL": "postgres://db/rak"})); err == nil || !strings.Contains(err.Error(), "RAK_MCP_TOKEN is not set") {
		t.Fatalf("no token: %v", err)
	}
	if _, err := LoadMCP(env(map[string]string{"DATABASE_URL": "postgres://db/rak", "RAK_MCP_TOKEN": "short"})); err == nil {
		t.Fatal("a short token")
	}
}

// The MCP server reads the engine service's address where its connection
// gives it, and refuses one that is not an address; unset, it has none.
func TestTheMCPServerReadsTheEnginesAddress(t *testing.T) {
	m := map[string]string{"DATABASE_URL": "postgres://db/rak", "RAK_MCP_TOKEN": strings.Repeat("t", 40)}
	if c, err := LoadMCP(env(m)); err != nil || c.EngineToolsURL != "" {
		t.Fatalf("unset: %q %v", c.EngineToolsURL, err)
	}
	m["ENGINE_TOOLS_URL"] = "http://engine-v3-00001.rak.svc.cluster.local"
	if c, err := LoadMCP(env(m)); err != nil || c.EngineToolsURL != m["ENGINE_TOOLS_URL"] {
		t.Fatalf("the connection: %q %v", c.EngineToolsURL, err)
	}
	for _, bad := range []string{"engine:8080", "ftp://engine", "http://", "http://engine?x=1"} {
		m["ENGINE_TOOLS_URL"] = bad
		if _, err := LoadMCP(env(m)); err == nil || !strings.Contains(err.Error(), "ENGINE_TOOLS_URL") {
			t.Errorf("%q was taken: %v", bad, err)
		}
	}
}

// The api reads the engine service's address too, which a move onto the
// engine checks an app's app.yaml with; unset, it has none.
func TestTheAPIReadsTheEnginesAddress(t *testing.T) {
	m := apiEnv()
	if c, err := LoadAPI(env(m)); err != nil || c.EngineToolsURL != "" {
		t.Fatalf("unset: %q %v", c.EngineToolsURL, err)
	}
	m["ENGINE_TOOLS_URL"] = "http://engine-v3-00001.rak.svc.cluster.local"
	if c, err := LoadAPI(env(m)); err != nil || c.EngineToolsURL != m["ENGINE_TOOLS_URL"] {
		t.Fatalf("the connection: %q %v", c.EngineToolsURL, err)
	}
	m["ENGINE_TOOLS_URL"] = "engine:8080"
	if _, err := LoadAPI(env(m)); err == nil || !strings.Contains(err.Error(), "ENGINE_TOOLS_URL") {
		t.Errorf("%q was taken: %v", m["ENGINE_TOOLS_URL"], err)
	}
}

// The api reads the Android service's address, which packages a live app as
// an Android app (docs/plans/android-app.md); unset, it makes none.
func TestTheAPIReadsTheAndroidServicesAddress(t *testing.T) {
	m := apiEnv()
	if c, err := LoadAPI(env(m)); err != nil || c.AndroidURL != "" {
		t.Fatalf("unset: %q %v", c.AndroidURL, err)
	}
	m["ANDROID_URL"] = "http://android-v1-00001.rak.svc.cluster.local/"
	if c, err := LoadAPI(env(m)); err != nil || c.AndroidURL != "http://android-v1-00001.rak.svc.cluster.local" {
		t.Fatalf("the connection: %q %v", c.AndroidURL, err)
	}
	for _, bad := range []string{"android:8080", "ftp://android", "http://android?x=1"} {
		m["ANDROID_URL"] = bad
		if _, err := LoadAPI(env(m)); err == nil || !strings.Contains(err.Error(), "ANDROID_URL") {
			t.Errorf("%q was taken: %v", bad, err)
		}
	}
}

// The steps after the first are built in one run only where RAK is set to
// (docs/plans/builder-loop.md): off unless RAK_STEPS_IN_ONE_RUN says true.
func TestTheStepsInOneRunAreOffUnlessSet(t *testing.T) {
	for v, want := range map[string]bool{"": false, "false": false, "true": true, "1": true, " true ": true} {
		m := apiEnv()
		m["RAK_STEPS_IN_ONE_RUN"] = v
		c, err := LoadAPI(env(m))
		if err != nil || c.StepsInOneRun != want {
			t.Errorf("RAK_STEPS_IN_ONE_RUN=%q read as %v, %v", v, c.StepsInOneRun, err)
		}
	}
}

// Pro previews are made for 100 projects unless RAK_PRO_PREVIEW_PROJECTS
// says otherwise; 0 makes none, and a value that cannot be read stops the
// api.
func TestTheProPreviewProjects(t *testing.T) {
	for v, want := range map[string]int{"": DefaultProPreviewProjects, "100": 100, "0": 0, " 7 ": 7} {
		m := apiEnv()
		m["RAK_PRO_PREVIEW_PROJECTS"] = v
		c, err := LoadAPI(env(m))
		if err != nil || c.ProPreviewProjects != want {
			t.Errorf("RAK_PRO_PREVIEW_PROJECTS=%q read as %d, %v", v, c.ProPreviewProjects, err)
		}
	}
	for _, bad := range []string{"-1", "many", "1.5"} {
		m := apiEnv()
		m["RAK_PRO_PREVIEW_PROJECTS"] = bad
		if _, err := LoadAPI(env(m)); err == nil || !strings.Contains(err.Error(), "RAK_PRO_PREVIEW_PROJECTS") {
			t.Errorf("RAK_PRO_PREVIEW_PROJECTS=%q: %v", bad, err)
		}
	}
}

// An app is given a database of its own only where RAK_OWN_APP_DATABASES
// says true; one that cannot be read stops the api.
func TestOwnAppDatabasesAreOffUnlessSet(t *testing.T) {
	for v, want := range map[string]bool{"": false, "false": false, "true": true, " true ": true} {
		m := apiEnv()
		m["RAK_OWN_APP_DATABASES"] = v
		c, err := LoadAPI(env(m))
		if err != nil || c.OwnAppDatabases != want {
			t.Errorf("RAK_OWN_APP_DATABASES=%q read as %v, %v", v, c.OwnAppDatabases, err)
		}
	}
	m := apiEnv()
	m["RAK_OWN_APP_DATABASES"] = "maybe"
	if _, err := LoadAPI(env(m)); err == nil || !strings.Contains(err.Error(), "RAK_OWN_APP_DATABASES") {
		t.Errorf("RAK_OWN_APP_DATABASES=maybe: %v", err)
	}
}
