package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Polign/recall/internal/recallsetup"
)

// testResolver resolves with a fixed environment.
func testResolver(env map[string]string) resolver {
	return resolver{env: func(k string) string { return env[k] }}
}

// flags parses args into a fresh set of database flags.
func flags(t *testing.T, args ...string) *dbFlags {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := addDatabaseFlags(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return f
}

func saveSetup(t *testing.T, dir string, cfg recallsetup.Config) {
	t.Helper()
	if err := recallsetup.Write(filepath.Join(dir, "config.json"), cfg); err != nil {
		t.Fatal(err)
	}
}

func TestResolveDatabase(t *testing.T) {
	legacyLocal := recallsetup.Config{Server: "/opt/polign-server", Key: "plgn_local", Collection: "c"} // a 0.22 local setup: no backend field
	legacyRemote := recallsetup.Config{URL: "http://memory.internal:23000", Key: "plgn_remote", Collection: "c"}
	qdrantSetup := recallsetup.Config{Backend: "qdrant", URL: "http://q:6333", Key: "qk", Collection: "c"}

	cases := []struct {
		name        string
		global, sub []string
		env         map[string]string
		saved       *recallsetup.Config
		explicitDir bool

		backend, url, key string
		backendFrom       string
		fromSetup         bool
		server            string
		wantErr           string
	}{
		{name: "nothing: local in the configuration directory", backend: "local", url: "DIR", backendFrom: "default"},
		{name: "RECALL_BACKEND alone takes the default URL", env: map[string]string{"RECALL_BACKEND": "qdrant"}, backend: "qdrant", url: "http://localhost:6333", backendFrom: "RECALL_BACKEND"},
		{name: "the three new variables", env: map[string]string{"RECALL_BACKEND": "pgvector", "RECALL_BACKEND_URL": "postgres://u@h/db", "RECALL_BACKEND_KEY": "pw"}, backend: "pgvector", url: "postgres://u@h/db", key: "pw", backendFrom: "RECALL_BACKEND"},
		{name: "flags before the command", global: []string{"-backend", "mongodb", "-url", "mongodb://h/db", "-key", "pw"}, backend: "mongodb", url: "mongodb://h/db", key: "pw", backendFrom: "-backend"},
		{name: "flags after the command win over flags before it", global: []string{"-backend", "qdrant"}, sub: []string{"-backend", "polign", "-url", "http://h:23000"}, backend: "polign", url: "http://h:23000", backendFrom: "-backend"},
		{name: "flag over environment", global: []string{"-url", "postgres://flag/db"}, env: map[string]string{"RECALL_BACKEND": "pgvector", "RECALL_BACKEND_URL": "postgres://env/db"}, backend: "pgvector", url: "postgres://flag/db"},
		// Names removed in 0.28.0: an error where 0.27 used them.
		{name: "POLIGN_URL alone", env: map[string]string{"POLIGN_URL": "http://h:23000"}, wantErr: "POLIGN_URL is no longer read"},
		{name: "POLIGN_URL over a saved local setup", saved: &legacyLocal, env: map[string]string{"POLIGN_URL": "http://h:23000"}, wantErr: "POLIGN_URL is no longer read"},
		{name: "POLIGN_URL over a saved remote setup", saved: &legacyRemote, env: map[string]string{"POLIGN_URL": "http://h:23000"}, wantErr: "POLIGN_URL is no longer read"},
		{name: "RECALL_BACKEND=polign with POLIGN_URL", env: map[string]string{"RECALL_BACKEND": "polign", "POLIGN_URL": "http://h:23000"}, wantErr: "set RECALL_BACKEND_URL instead"},
		{name: "RECALL_BACKEND=qdrant with QDRANT_URL", env: map[string]string{"RECALL_BACKEND": "qdrant", "QDRANT_URL": "http://q:6333"}, wantErr: "QDRANT_URL is no longer read"},
		{name: "RECALL_BACKEND=pgvector with DATABASE_URL", env: map[string]string{"RECALL_BACKEND": "pgvector", "DATABASE_URL": "postgres://h/db"}, wantErr: "DATABASE_URL is no longer read"},
		{name: "RECALL_BACKEND=mongodb with MONGODB_URI", env: map[string]string{"RECALL_BACKEND": "mongodb", "MONGODB_URI": "mongodb://h/db"}, wantErr: "MONGODB_URI is no longer read"},
		{name: "a new URL with POLIGN_API_KEY", env: map[string]string{"RECALL_BACKEND_URL": "http://h:23000", "POLIGN_API_KEY": "secret"}, wantErr: "set RECALL_BACKEND_KEY instead"},
		{name: "a new URL with QDRANT_API_KEY", env: map[string]string{"RECALL_BACKEND": "qdrant", "QDRANT_API_KEY": "secret"}, wantErr: "QDRANT_API_KEY is no longer read"},
		{name: "a new URL with MONGODB_PASSWORD", env: map[string]string{"RECALL_BACKEND": "mongodb", "RECALL_BACKEND_URL": "mongodb://h/db", "MONGODB_PASSWORD": "secret"}, wantErr: "MONGODB_PASSWORD is no longer read"},
		// And ignored where 0.27 ignored them.
		{name: "both names set, as the Helm chart does", env: map[string]string{"RECALL_BACKEND": "polign", "RECALL_BACKEND_URL": "http://new:23000", "POLIGN_URL": "http://old:23000", "RECALL_BACKEND_KEY": "new", "POLIGN_API_KEY": "old"}, backend: "polign", url: "http://new:23000", key: "new"},
		{name: "flags over the old names", global: []string{"-url", "http://flag:23000", "-key", ""}, env: map[string]string{"POLIGN_URL": "http://old:23000", "POLIGN_API_KEY": "old"}, backend: "polign", url: "http://flag:23000"},
		{name: "RECALL_BACKEND=local with the old names", env: map[string]string{"RECALL_BACKEND": "local", "POLIGN_URL": "http://old:23000", "POLIGN_API_KEY": "old"}, backend: "local", url: "DIR"},
		{name: "another backend's old names", env: map[string]string{"RECALL_BACKEND": "polign", "QDRANT_URL": "http://q:6333", "QDRANT_API_KEY": "qk"}, backend: "polign", url: "http://localhost:23000"},
		{name: "PGPASSWORD is left to PostgreSQL", env: map[string]string{"RECALL_BACKEND": "pgvector", "RECALL_BACKEND_URL": "postgres://h/db", "PGPASSWORD": "pw"}, backend: "pgvector", url: "postgres://h/db"},
		{name: "new URL name wins over the old", env: map[string]string{"RECALL_BACKEND": "qdrant", "RECALL_BACKEND_URL": "http://new:6333", "QDRANT_URL": "http://old:6333"}, backend: "qdrant", url: "http://new:6333"},
		{name: "another application's DATABASE_URL is not followed", env: map[string]string{"DATABASE_URL": "postgres://app/db"}, backend: "local", url: "DIR"},
		// Saved setups.
		{name: "a 0.22 local setup", saved: &legacyLocal, backend: "local", url: "DIR", server: "/opt/polign-server", fromSetup: true, backendFrom: "the setup saved in DIR"},
		{name: "a 0.22 remote setup", saved: &legacyRemote, backend: "polign", url: "http://memory.internal:23000", key: "plgn_remote", fromSetup: true},
		{name: "a saved qdrant setup", saved: &qdrantSetup, backend: "qdrant", url: "http://q:6333", key: "qk", fromSetup: true},
		{name: "an explicit -config-dir beats the environment", saved: &legacyRemote, explicitDir: true, env: map[string]string{"POLIGN_URL": "http://other:23000", "RECALL_BACKEND": "qdrant"}, backend: "polign", url: "http://memory.internal:23000", key: "plgn_remote", fromSetup: true},
		{name: "an explicit -config-dir with nothing saved", explicitDir: true, wantErr: "no setup is saved"},
		{name: "RECALL_BACKEND matching the saved setup takes its URL", saved: &qdrantSetup, env: map[string]string{"RECALL_BACKEND": "qdrant"}, backend: "qdrant", url: "http://q:6333", key: "qk", fromSetup: true},
		{name: "a different backend ignores the saved setup", saved: &qdrantSetup, env: map[string]string{"RECALL_BACKEND": "polign"}, backend: "polign", url: "http://localhost:23000", fromSetup: false},
		// Mismatches.
		{name: "a postgres URL on the default backend", env: map[string]string{"RECALL_BACKEND_URL": "postgres://h/db"}, wantErr: "Set RECALL_BACKEND=pgvector"},
		{name: "an http URL alone means polign, as before 0.23", env: map[string]string{"RECALL_BACKEND_URL": "http://h:23000"}, backend: "polign", url: "http://h:23000", backendFrom: "the URL from RECALL_BACKEND_URL"},
		{name: "-url alone means polign, as recall -url X serve always did", global: []string{"-url", "http://polign:23000"}, backend: "polign", url: "http://polign:23000", backendFrom: "the URL from -url"},
		{name: "-url alone beats a saved local setup", saved: &legacyLocal, global: []string{"-url", "http://polign:23000"}, backend: "polign", url: "http://polign:23000", fromSetup: false},
		{name: "the local option rides on the URL", global: []string{"-url", "/tmp/mem?server=/opt/bin/polign-server"}, backend: "local", url: "/tmp/mem", server: "/opt/bin/polign-server"},
		{name: "an explicit empty key sends none", global: []string{"-key", ""}, env: map[string]string{"RECALL_BACKEND": "qdrant", "RECALL_BACKEND_KEY": "secret"}, backend: "qdrant", url: "http://localhost:6333", key: ""},
		{name: "an explicit -config-dir with -url keeps the saved key to itself", saved: &legacyRemote, explicitDir: true, global: []string{"-url", "http://other:23000"}, backend: "polign", url: "http://other:23000", key: "", fromSetup: false},
		{name: "a mongodb URL on pgvector", env: map[string]string{"RECALL_BACKEND": "pgvector", "RECALL_BACKEND_URL": "mongodb://h/db"}, wantErr: "Set RECALL_BACKEND=mongodb"},
		{name: "a directory on polign", global: []string{"-backend", "polign", "-url", "/tmp/memory"}, wantErr: "not in the polign backend's form"},
		{name: "an unknown backend", env: map[string]string{"RECALL_BACKEND": "redis"}, wantErr: "unknown backend"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			home := filepath.Join(t.TempDir(), "home")
			t.Setenv("RECALL_HOME", home)
			if tc.saved != nil {
				saveSetup(t, dir, *tc.saved)
			}
			r := testResolver(tc.env)
			d, err := r.resolve(flags(t, tc.global...), flags(t, tc.sub...), dir, tc.explicitDir)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if strings.Contains(err.Error(), "secret") {
					t.Fatalf("the error prints a key: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantURL := strings.NewReplacer("HOME", home, "DIR", dir).Replace(tc.url)
			if d.Backend != tc.backend || d.URL != wantURL || d.Key != tc.key {
				t.Fatalf("got %s %s key %q; want %s %s key %q", d.Backend, d.URL, d.Key, tc.backend, wantURL, tc.key)
			}
			if tc.backendFrom != "" && d.BackendFrom != strings.ReplaceAll(tc.backendFrom, "DIR", dir) {
				t.Fatalf("backend from %q, want %q", d.BackendFrom, tc.backendFrom)
			}
			if d.fromSetup() != tc.fromSetup {
				t.Fatalf("fromSetup = %v, want %v", d.fromSetup(), tc.fromSetup)
			}
			if d.Params["server"] != tc.server {
				t.Fatalf("server = %q, want %q", d.Params["server"], tc.server)
			}
		})
	}
}

func TestDatabaseFlagsGivenMeansSetEvenWhenEmpty(t *testing.T) {
	f := flags(t, "-key", "")
	if !f.given("key") || f.given("url") {
		t.Fatalf("given: key %v url %v", f.given("key"), f.given("url"))
	}
	var none *dbFlags
	if none.given("key") {
		t.Fatal("a nil flag set reported a flag")
	}
}

func TestOldSettingsAreRefusedUnlessOverridden(t *testing.T) {
	orig := databases
	t.Cleanup(func() { databases = orig })
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{name: "old name alone", env: map[string]string{"POLIGN_COLLECTION": "old"}, want: "set RECALL_COLLECTION instead"},
		{name: "a name with a dash", env: map[string]string{"POLIGN_EMBED_MODEL": "old"}, want: "set RECALL_EMBED_MODEL instead"},
		{name: "new name too", env: map[string]string{"POLIGN_COLLECTION": "old", "RECALL_COLLECTION": "new"}},
		{name: "flag given", args: []string{"-collection", "flag"}, env: map[string]string{"POLIGN_COLLECTION": "old"}},
		{name: "another flag given", args: []string{"-predicates", "p.json"}, env: map[string]string{"POLIGN_COLLECTION": "old"}, want: "POLIGN_COLLECTION"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			databases = testResolver(tc.env)
			if got := setting("COLLECTION"); got != tc.env["RECALL_COLLECTION"] {
				t.Fatalf("setting read %q", got)
			}
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			for _, name := range memoryFlags {
				fs.String(name, "", "")
			}
			if err := fs.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			err := refuseFlagSettings(fs, memoryFlags...)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// The commands themselves refuse an old setting before they open a database,
// and a saved setup that decides the setting is served as before.
func TestCommandsRefuseOldSettings(t *testing.T) {
	orig := databases
	t.Cleanup(func() { databases = orig })
	t.Setenv("RECALL_HOME", t.TempDir())
	for name, run := range map[string]func() error{
		"mcp":     func() error { return cmdMCP(nil, nil) },
		"serve":   func() error { return cmdServe(nil, nil) },
		"key":     func() error { return cmdKey(nil, []string{"list"}, io.Discard) },
		"explain": func() error { return cmdExplain(nil, []string{"anything"}, io.Discard) },
		"doctor":  func() error { return cmdRecall(nil, []string{"doctor"}, io.Discard) },
	} {
		databases = testResolver(map[string]string{"RECALL_BACKEND": "polign", "RECALL_BACKEND_URL": "http://127.0.0.1:1", "POLIGN_COLLECTION": "old"})
		if err := run(); err == nil || !strings.Contains(err.Error(), "POLIGN_COLLECTION is no longer read") {
			t.Errorf("%s: %v", name, err)
		}
	}

	dir := t.TempDir()
	saveSetup(t, dir, recallsetup.Config{Backend: "polign", URL: "http://127.0.0.1:1", Collection: "saved"})
	databases = testResolver(map[string]string{"POLIGN_COLLECTION": "old", "POLIGN_PREDICATES": "old.json"})
	if err := cmdMCP(nil, []string{"-config-dir", dir}); err != nil {
		t.Errorf("a saved setup fixes these settings, got %v", err)
	}
	databases = testResolver(map[string]string{"POLIGN_EXTRACT_MODEL": "old"})
	if err := cmdMCP(nil, []string{"-config-dir", dir}); err == nil || !strings.Contains(err.Error(), "POLIGN_EXTRACT_MODEL is no longer read") {
		t.Errorf("saved setup with an old model: %v", err)
	}
}

func TestCheckHome(t *testing.T) {
	t.Setenv("RECALL_HOME", "")
	t.Setenv("POLIGN_RECALL_HOME", "/old")
	for _, cmd := range []string{"mcp", "serve", "setup", "doctor", "telemetry", "agent"} {
		if err := checkHome(cmd, nil); err == nil || !strings.Contains(err.Error(), "set RECALL_HOME") {
			t.Errorf("%s: %v", cmd, err)
		}
	}
	if err := checkHome("mcp", []string{"-help"}); err != nil {
		t.Errorf("help: %v", err)
	}
	for _, cmd := range []string{"skill", "connect"} {
		if err := checkHome(cmd, nil); err != nil {
			t.Errorf("%s does not use the home: %v", cmd, err)
		}
	}
	t.Setenv("RECALL_HOME", "/new")
	if err := checkHome("mcp", nil); err != nil {
		t.Errorf("with RECALL_HOME: %v", err)
	}
}

func TestSetupTargetKeepsTheSavedDatabaseUnlessAFlagChangesIt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RECALL_HOME", filepath.Join(t.TempDir(), "home"))
	saved := recallsetup.Config{Backend: "qdrant", URL: "http://q:6333", Key: "qk", Collection: "c"}
	saveSetup(t, dir, saved)
	orig := databases
	databases.env = func(k string) string {
		return map[string]string{"RECALL_BACKEND": "polign", "RECALL_BACKEND_URL": "http://env:23000"}[k]
	}
	t.Cleanup(func() { databases = orig })

	// A rerun with no database flag keeps what was saved, whatever the
	// environment says.
	d, err := setupTarget(flags(t), flags(t), dir, saved, false)
	if err != nil || d.Backend != "qdrant" || d.URL != "http://q:6333" || d.Key != "qk" {
		t.Fatalf("rerun = %v %v", d, err)
	}
	// -url alone keeps the saved backend when the URL fits it.
	d, err = setupTarget(flags(t), flags(t, "-url", "http://q2:6333"), dir, saved, false)
	if err != nil || d.Backend != "qdrant" || d.URL != "http://q2:6333" || d.Key != "" {
		t.Fatalf("-url on qdrant = %v %v", d, err)
	}
	// -url alone on a local setup means polign.
	local := recallsetup.Config{Server: "/opt/polign-server", Collection: "c"}
	d, err = setupTarget(flags(t), flags(t, "-url", "http://h:23000"), dir, local, false)
	if err != nil || d.Backend != "polign" || d.URL != "http://h:23000" {
		t.Fatalf("-url on local = %v %v", d, err)
	}
	// -backend alone takes the URL from the environment, not the saved one.
	d, err = setupTarget(flags(t), flags(t, "-backend", "polign"), dir, saved, false)
	if err != nil || d.Backend != "polign" || d.URL != "http://env:23000" {
		t.Fatalf("-backend = %v %v", d, err)
	}
	// A first setup keeps the local database in the configuration directory.
	databases.env = func(string) string { return "" }
	fresh := t.TempDir()
	d, err = setupTarget(flags(t), flags(t), fresh, recallsetup.Config{}, true)
	if err != nil || d.Backend != "local" || d.URL != fresh {
		t.Fatalf("first = %v %v", d, err)
	}
}

func TestSetupDatabaseReadsA022LocalSetup(t *testing.T) {
	dir := t.TempDir()
	d := setupDatabase(dir, recallsetup.Config{Server: "/opt/polign-server", Key: "plgn_x"})
	if d.Backend != "local" || d.URL != dir || d.Params["server"] != "/opt/polign-server" || !d.fromSetup() {
		t.Fatalf("%+v", d)
	}
	if !strings.Contains(d.String(), dir) {
		t.Fatalf("String() = %q", d.String())
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
}

func TestInitializeReportsTheDatabase(t *testing.T) {
	d := database{Backend: "local", URL: t.TempDir()}
	s := &mcpServer{api: &api{base: "http://unused"}, database: d.report(&api{base: "http://127.0.0.1:9"})}
	reply := s.initialize(nil).(map[string]any)
	info := reply["serverInfo"].(map[string]any)
	got := info["database"].(map[string]any)
	if got["backend"] != "local" || got["url"] != d.URL || got["server"] != "http://127.0.0.1:9" {
		t.Fatalf("database = %v", got)
	}
	if _, leaked := got["key"]; leaked {
		t.Fatal("the key must not be reported")
	}
	bare := (&mcpServer{api: &api{base: "http://unused"}}).initialize(nil).(map[string]any)
	if _, ok := bare["serverInfo"].(map[string]any)["database"]; ok {
		t.Fatal("a server with no database resolved reported one")
	}
	remote := database{Backend: "qdrant", URL: "http://q:6333", Key: "secret"}.report(&api{base: "http://q:6333"})
	if remote["server"] != nil || remote["url"] != "http://q:6333" {
		t.Fatalf("remote = %v", remote)
	}
}
