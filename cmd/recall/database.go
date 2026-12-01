package main

// One way to say where memory lives. Three things describe the database,
// the same three for every backend and every command:
//
//	-backend NAME   RECALL_BACKEND       local, polign, pgvector, mongodb, qdrant
//	-url URL        RECALL_BACKEND_URL   in the backend's own form
//	-key KEY        RECALL_BACKEND_KEY   when the backend takes one and the URL does not carry it
//
// Each resolves in the same order: the flag, the environment, the setup
// recall setup saved, the default. With nothing given the backend is local,
// a polign_db Recall runs itself in local.Home(). Anything a backend wants
// beyond that is a query key on the URL (postgres://host/db?schema=memory),
// which recall.OpenBackend hands to the driver.
//
// The names used before 0.23.0 (POLIGN_URL, QDRANT_URL, DATABASE_URL, their
// keys, and POLIGN_ for Recall's own settings) were removed in 0.28.0. Where
// 0.27 would have used one, the command stops and names its replacement:
// ignoring it would open a different database, and memory would look lost.
// One that a flag, a new name or a saved setup overrides is not looked at.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Polign/recall"
	"github.com/Polign/recall/backend/local"
	"github.com/Polign/recall/internal/recallhome"
	"github.com/Polign/recall/internal/recallsetup"
)

// removedNames are the variables each backend read its URL and key from
// until 0.28.0. PGPASSWORD is not here: it is PostgreSQL's own variable,
// which the pgvector driver reads when neither the URL nor
// RECALL_BACKEND_KEY carries a password.
var removedNames = map[string]struct{ url, key string }{
	"polign":   {"POLIGN_URL", "POLIGN_API_KEY"},
	"pgvector": {"DATABASE_URL", ""},
	"mongodb":  {"MONGODB_URI", "MONGODB_PASSWORD"},
	"qdrant":   {"QDRANT_URL", "QDRANT_API_KEY"},
}

// dbFlags are the three database flags, on the command line before the
// subcommand or after it.
type dbFlags struct {
	fs                *flag.FlagSet
	backend, url, key *string
}

// addDatabaseFlags defines the database flags on fs.
func addDatabaseFlags(fs *flag.FlagSet) *dbFlags {
	f := &dbFlags{fs: fs}
	f.backend = fs.String("backend", "", "which backend keeps memory: "+strings.Join(recall.Backends(), ", ")+" (default $RECALL_BACKEND, then the saved setup's, then local: a polign_db recall runs itself in "+local.Home()+")")
	f.url = fs.String("url", "", "where the database is, in the backend's own form: a directory for local, http://host:23000 for polign, postgres://user@host/db for pgvector, mongodb://host/db for mongodb, http://host:6333 for qdrant; options go on the query string, such as ?schema=memory (default $RECALL_BACKEND_URL, then the saved setup's, then the backend's default)")
	f.key = fs.String("key", "", "the database credential when the backend takes one and the URL does not carry it: the API key of polign and qdrant, the password of pgvector and mongodb (default $RECALL_BACKEND_KEY, then the saved setup's)")
	return f
}

// given reports whether the flag was set on the command line, so that an
// empty value given on purpose still counts.
func (f *dbFlags) given(name string) bool {
	if f == nil {
		return false
	}
	set := false
	f.fs.Visit(func(fl *flag.Flag) { set = set || fl.Name == name })
	return set
}

func (f *dbFlags) value(name string) string {
	switch name {
	case "backend":
		return *f.backend
	case "url":
		return *f.url
	}
	return *f.key
}

// database is where memory lives, resolved, with where each part came from.
type database struct {
	Backend string
	URL     string
	Key     string
	// Params are the backend's options not carried on the URL: the local
	// backend's polign-server, from a saved setup.
	Params map[string]string
	// BackendFrom, URLFrom and KeyFrom say which flag, variable or file
	// decided each part, for doctor and for error messages.
	BackendFrom, URLFrom, KeyFrom string
	// Dir is the configuration directory consulted for a saved setup.
	Dir string
	// Setup is the saved setup, when it supplied the backend or the URL.
	Setup *recallsetup.Config
}

// String names the database without its key.
func (d database) String() string {
	return d.Backend + " " + d.displayURL()
}

func (d database) displayURL() string {
	if d.Backend == local.Name {
		if dir, err := local.Resolve(d.URL); err == nil {
			return dir
		}
	}
	return d.URL
}

// sources says where each part came from, for doctor.
func (d database) sources() string {
	s := "backend from " + d.BackendFrom + ", URL from " + d.URLFrom
	if d.Key != "" {
		s += ", key from " + d.KeyFrom
	}
	return s
}

// report is what the MCP initialize reply says about where memory lives,
// for a client that named nothing: the backend and URL, and for the local
// backend the address its server listens on. Never the key.
func (d database) report(c *api) map[string]any {
	out := map[string]any{"backend": d.Backend, "url": d.displayURL()}
	if d.Backend == local.Name && c != nil {
		out["server"] = c.base
	}
	return out
}

// fromSetup reports whether the saved setup decided where memory lives, so a
// command can also take its collection, predicates and embedder.
func (d database) fromSetup() bool { return d.Setup != nil }

// connect returns the HTTP client the memory layer opens the backend with.
// For the local backend this starts the directory's server when it is not
// running and connects to it as a polign_db.
func (d database) connect(ctx context.Context) (*api, error) {
	if d.Backend == local.Name {
		conn, err := local.Ensure(ctx, local.Options{Dir: d.URL, Server: d.Params["server"]})
		if err != nil {
			return nil, err
		}
		return &api{base: conn.URL, key: conn.Key, backend: "polign"}, nil
	}
	return &api{base: strings.TrimRight(d.URL, "/"), key: d.Key, backend: d.Backend, params: d.Params}, nil
}

// resolver works out the database from flags, the environment, a saved
// setup and the defaults. Tests give it their own environment.
type resolver struct {
	env func(string) string
}

var databases = resolver{env: os.Getenv}

// resolveDatabase is databases.resolve.
func resolveDatabase(global, sub *dbFlags, dir string, explicitDir bool) (database, error) {
	return databases.resolve(global, sub, dir, explicitDir)
}

// resolve finds the database. dir is the configuration directory, consulted
// for a saved setup; explicitDir means the command line named it, which the
// plugin's launcher does so that a stray variable cannot redirect Claude's
// memory, and then the saved setup wins over the environment.
func (r resolver) resolve(global, sub *dbFlags, dir string, explicitDir bool) (database, error) {
	d := database{Dir: dir, Params: map[string]string{}}
	// flag is the value and source of a database flag, from after the
	// command first, then before it. A flag given empty on purpose still
	// counts as given, so -key '' sends no key whatever the environment says.
	flag := func(name string) (value, from string) {
		for _, f := range []*dbFlags{sub, global} {
			if f.given(name) {
				return f.value(name), "-" + name
			}
		}
		return "", ""
	}
	var saved *recallsetup.Config
	if dir != "" {
		var cfg recallsetup.Config
		if err := recallsetup.Read(filepath.Join(dir, "config.json"), &cfg); err == nil {
			saved = &cfg
		} else if explicitDir {
			return d, fmt.Errorf("no setup is saved in %s; run recall setup (%w)", dir, err)
		}
	}
	// The saved setup decides where memory lives when it supplies the URL;
	// its collection, predicates and embedder then apply too (fromSetup).
	useSaved := func(what string) {
		switch what {
		case "backend":
			d.Backend, d.BackendFrom = saved.BackendName(), "the setup saved in "+dir
		case "url":
			d.Setup = saved
			d.URL, d.URLFrom = saved.URL, "the setup saved in "+dir
			if saved.BackendName() == local.Name {
				if d.URL == "" {
					d.URL = dir
				}
				if saved.Server != "" {
					d.Params["server"] = saved.Server
				}
			}
		case "key":
			// The local backend's key lives in its directory, not here.
			if saved.BackendName() != local.Name {
				d.Key, d.KeyFrom = saved.Key, "the setup saved in "+dir
			}
		}
	}

	// The backend.
	d.Backend, d.BackendFrom = flag("backend")
	if d.Backend == "" && explicitDir {
		useSaved("backend")
	}
	if d.Backend == "" {
		if v := r.env("RECALL_BACKEND"); v != "" {
			d.Backend, d.BackendFrom = v, "RECALL_BACKEND"
		}
	}
	if d.Backend == "" {
		// An http(s) URL on its own (-url or RECALL_BACKEND_URL) means a
		// polign_db there, and it beats the saved setup as the environment
		// does here. A URL in another backend's form does not pick that
		// backend: -backend decides (see fits).
		url, from := flag("url")
		if from == "" {
			if v := r.env("RECALL_BACKEND_URL"); v != "" {
				url, from = v, "RECALL_BACKEND_URL"
			} else if s := urlScheme(r.env("POLIGN_URL")); s == "http" || s == "https" {
				return d, errors.New("POLIGN_URL is no longer read (removed in 0.28.0). To keep using the polign_db it names, set RECALL_BACKEND=polign and RECALL_BACKEND_URL to its value; for the local database set RECALL_BACKEND=local")
			}
		}
		if scheme := urlScheme(url); scheme == "http" || scheme == "https" {
			d.Backend, d.BackendFrom = "polign", "the URL from "+from
		}
	}
	if d.Backend == "" && saved != nil {
		useSaved("backend")
	}
	if d.Backend == "" {
		d.Backend, d.BackendFrom = local.Name, "default"
	}
	driver, ok := recall.LookupBackend(d.Backend)
	if !ok {
		return d, fmt.Errorf("unknown backend %q from %s (want one of %s)", d.Backend, d.BackendFrom, strings.Join(recall.Backends(), ", "))
	}
	savedFits := saved != nil && saved.BackendName() == d.Backend
	removed := removedNames[d.Backend]

	// The URL.
	d.URL, d.URLFrom = flag("url")
	urlGiven := d.URLFrom != ""
	if d.URL == "" && !urlGiven && explicitDir && savedFits {
		useSaved("url")
	}
	if d.URL == "" && !urlGiven {
		if v := r.env("RECALL_BACKEND_URL"); v != "" {
			d.URL, d.URLFrom = v, "RECALL_BACKEND_URL"
		}
	}
	if d.URL == "" && !urlGiven {
		if err := r.refuse(removed.url, "RECALL_BACKEND_URL"); err != nil {
			return d, err
		}
	}
	if d.URL == "" && !urlGiven && savedFits {
		useSaved("url")
	}
	if d.URL == "" {
		d.URL, d.URLFrom = driver.DefaultURL, "default"
		if d.Backend == local.Name {
			// The local database lives in the configuration directory, as
			// recall setup -local has always kept it; that is RECALL_HOME
			// unless -config-dir says otherwise.
			d.URL = dir
			if d.URL == "" {
				d.URL = local.Home()
			}
			if d.URL == "" {
				return d, errors.New("no home directory for the local database; set RECALL_HOME or name a database with -backend and -url")
			}
		}
	}
	if err := fits(d.Backend, d.URL, d.URLFrom); err != nil {
		return d, err
	}
	if d.Backend == local.Name && strings.Contains(d.URL, "?") {
		// The local backend's one option rides on its URL like the others'
		// (?server=/path/to/polign-server); take it off before the URL is
		// used as a directory.
		rest, params, err := recall.SplitParams(d.URL, []string{"server"})
		if err != nil {
			return d, fmt.Errorf("the URL from %s: %w", d.URLFrom, err)
		}
		d.URL = rest
		for k, v := range params {
			d.Params[k] = v
		}
	}

	// The key. A saved key goes only to the saved URL, never to a server
	// named elsewhere.
	urlFromSetup := d.URLFrom == "the setup saved in "+dir
	d.Key, d.KeyFrom = flag("key")
	keyGiven := d.KeyFrom != ""
	if d.Key == "" && !keyGiven && explicitDir && savedFits && urlFromSetup {
		useSaved("key")
	}
	if d.Key == "" && !keyGiven {
		if v := r.env("RECALL_BACKEND_KEY"); v != "" {
			d.Key, d.KeyFrom = v, "RECALL_BACKEND_KEY"
		}
	}
	if d.Key == "" && !keyGiven {
		if err := r.refuse(removed.key, "RECALL_BACKEND_KEY"); err != nil {
			return d, fmt.Errorf("%w (or pass -key '' to send no key)", err)
		}
	}
	if d.Key == "" && !keyGiven && savedFits && urlFromSetup {
		useSaved("key")
	}
	if d.Key == "" {
		d.KeyFrom = "none"
	}
	return d, nil
}

// urlScheme is the scheme of rawURL in lower case, or "" for none.
func urlScheme(rawURL string) string {
	if i := strings.Index(rawURL, "://"); i >= 0 {
		return strings.ToLower(rawURL[:i])
	}
	return ""
}

// fits checks that the URL is in the backend's own form, so that a
// connection string meant for one database is never handed to another. The
// error names the backend the URL fits.
func fits(backend, rawURL, from string) error {
	scheme := urlScheme(rawURL)
	var want []string
	switch backend {
	case local.Name:
		want = []string{""}
	case "polign", "qdrant":
		want = []string{"http", "https"}
	case "pgvector":
		want = []string{"postgres", "postgresql"}
	case "mongodb":
		want = []string{"mongodb", "mongodb+srv"}
	default:
		return nil
	}
	for _, w := range want {
		if scheme == w {
			return nil
		}
	}
	form := "a directory"
	if want[0] != "" {
		form = "a " + strings.Join(want, ":// or ") + ":// URL"
	}
	msg := fmt.Sprintf("the URL from %s is not in the %s backend's form (%s)", from, backend, form)
	switch other := backendForScheme(scheme); {
	case other != "":
		msg += fmt.Sprintf("; it looks like a %s URL. Set RECALL_BACKEND=%s to use it, or change the URL", other, other)
	case scheme == "http" || scheme == "https":
		msg += "; it looks like a polign or qdrant URL. Set RECALL_BACKEND to one of them, or change the URL"
	}
	return errors.New(msg)
}

// backendForScheme names the backend a URL scheme belongs to, when only one
// does. http is shared by polign and qdrant, so it names neither.
func backendForScheme(scheme string) string {
	switch scheme {
	case "postgres", "postgresql":
		return "pgvector"
	case "mongodb", "mongodb+srv":
		return "mongodb"
	case "":
		return local.Name
	}
	return ""
}

// refuse is the error for a removed variable that is still set, naming its
// replacement. It never prints the value, which may be a key. Call it only
// where 0.27 would have used the variable.
func (r resolver) refuse(old, replacement string) error {
	if old == "" || r.env(old) == "" {
		return nil
	}
	return fmt.Errorf("%s is no longer read (removed in 0.28.0); set %s instead", old, replacement)
}

// setting reads one of Recall's own settings, RECALL_<name>.
func setting(name string) string { return databases.setting(name) }

func (r resolver) setting(name string) string { return r.env("RECALL_" + name) }

// refuseSettings is refuse for Recall's own settings, whose POLIGN_<name>
// spelling was removed. Settings are read as flag defaults, before the flags
// are parsed, so a command calls this once it knows which ones it uses.
func (r resolver) refuseSettings(names ...string) error {
	for _, name := range names {
		if r.setting(name) != "" {
			continue
		}
		if err := r.refuse("POLIGN_"+name, "RECALL_"+name); err != nil {
			return err
		}
	}
	return nil
}

// refuseFlagSettings is refuseSettings for the settings behind these flags
// (embed-model is EMBED_MODEL), skipping a flag given on the command line.
func refuseFlagSettings(fs *flag.FlagSet, flags ...string) error {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for _, name := range flags {
		if given[name] {
			continue
		}
		if err := databases.refuseSettings(strings.ToUpper(strings.ReplaceAll(name, "-", "_"))); err != nil {
			return err
		}
	}
	return nil
}

// memoryFlags are the flags mcp and serve take their memory settings from.
var memoryFlags = []string{"collection", "predicates", "embed-url", "embed-model", "extract-model"}

// checkHome refuses POLIGN_RECALL_HOME for a command that uses Recall's home.
// The home holds more than the local database (the saved setup, models and
// the choice to turn usage statistics off), so this runs before any of it is
// read. Help still prints: the Claude plugin looks for recall with it.
func checkHome(cmd string, args []string) error {
	switch cmd {
	case "mcp", "serve", "key", "explain", "history", "ask", "diff", "agent", "reembed", "setup", "doctor", "telemetry":
	default:
		return nil
	}
	for _, a := range args {
		if a == "-h" || a == "--h" || a == "-help" || a == "--help" {
			return nil
		}
	}
	return recallhome.Check()
}

// settingOr is setting with a default.
func settingOr(name, def string) string {
	if v := setting(name); v != "" {
		return v
	}
	return def
}

// recallHome is the configuration directory: local.Home().
func recallHome() string { return local.Home() }
