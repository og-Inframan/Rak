package template

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The starter's frame (.rak/frontend.md): every app RAK builds is a phone
// app from its first build (a tab bar, a back bar, sheets and toasts over the
// page, skeletons, an app's feel), in every language its spec gives, and
// guarded against the screens that broke owners' apps (a blank page, an
// import left out). Its own tests run with the starter's
// (TestTheStarterAppBuildsAndPasses); these hold the pieces a builder is
// told of to the starter.

func TestTheStarterIsAPhoneApp(t *testing.T) {
	out := rendered(t)
	src := func(name string) string {
		t.Helper()
		b, ok := out["frontend/src/"+name]
		if !ok {
			t.Fatalf("the starter has no frontend/src/%s", name)
		}
		return string(b)
	}
	has := func(name string, wants ...string) {
		t.Helper()
		text := src(name)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("frontend/src/%s does not say %q", name, want)
			}
		}
	}

	// What is drawn over the page is drawn in document.body, never inside
	// the page, whose transition would hold it under the header and tabs.
	has("components/Sheet.jsx", "createPortal(children, document.body)", `role="dialog"`, `aria-modal="true"`, "'Escape'", "is-locked")
	has("components/Toast.jsx", "<Portal>", `aria-live="polite"`)
	has("components/ActionBar.jsx", "<Portal>")
	// The shell: tabs from the routes, a back bar that goes home where the
	// screen was opened directly, each screen failing on its own.
	has("components/Layout.jsx", "export function useScreen", "location.key !== 'default'", "navigate(-1)",
		"<ErrorBoundary>", `<div className="page" key={here}>`, "tabs.length >= 2", "<TabBar tabs={tabs} />")
	has("routes.jsx", "export const ROUTES", "export const ROUTES_OF = { main: ROUTES }", "tab: { word: 'tab.home', icon: 'home' }")
	has("App.jsx", "const app = currentApp();", "ROUTES_OF[app?.name] || ROUTES_OF.main", "export function AppProviders",
		"<ErrorBoundary whole>", "<LanguageProvider>", "<ToastProvider>")
	has("main.jsx", "<AppProviders>")
	has("components/States.jsx", "export function useLoad", "export function Loaded", "status: 'loading'", "SKELETONS")
	has("components/ProfileForm.jsx", "export function useSaveForm", "disabled={!form.dirty || form.saving}", "t('form.saving')",
		"t('form.saved')", "err?.body?.fields", "t('account.signOutTitle')")
	// Every word through the table: the API's own sentences too.
	has("lib/api.js", "word('api.offline')", "word('api.failed'")
	has("app.js", "export const LANGUAGES = ['en'];")
	has("i18n/words.js", "en: { name: 'English', lang: 'en' }", "hi: { name: 'हिन्दी', lang: 'hi', font: 'Noto Sans Devanagari' }",
		"hinglish: { name: 'Hinglish', lang: 'hi-Latn' }")
	has("i18n/language.jsx", "export function useWords", "export function usePersonLanguage", "localStorage",
		"document.documentElement.lang", "fonts.googleapis.com/css2", "throw new Error(`i18n/words.js: ${problem}`)")
	has("i18n/words.test.js", "has no ${language}", "every word the code asks for is a row of the table")
	has("routes.test.jsx", "data-crashed", "drew a blank screen", "has :params and no example path to open")

	// An app's feel, in the base styles.
	has("styles.css", "-webkit-tap-highlight-color: transparent", "overscroll-behavior: none", "overflow-x: clip",
		"-webkit-touch-callout: none", "user-select: none", "touch-action: manipulation", "font-size: max(16px, 1rem)",
		"env(safe-area-inset-bottom", "env(safe-area-inset-top", ".button:active:not(:disabled)", "@media (prefers-reduced-motion: reduce)",
		`--font-scripts: "Noto Sans Devanagari", sans-serif;`, "font-family: var(--font-body), var(--font-scripts);")
	page := regexp.MustCompile(`(?s)\.page \{.*?animation: page-in [^;]*;`).FindString(src("styles.css"))
	if !strings.HasSuffix(page, " backwards;") {
		t.Errorf("a screen's transition is %q: one that keeps its transform (forwards, both) holds what is fixed inside it", page)
	}
	if strings.Contains(src("styles.css"), "spinner") || strings.Contains(src("components/States.jsx"), "spinner") {
		t.Error("the starter still draws a spinner: what loads is drawn as its shape")
	}

	// The lint, run by .rak/tc.sh check.
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
		Dev     map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(out["frontend/package.json"], &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Scripts["lint"] != "eslint ." {
		t.Errorf("package.json's lint is %q", pkg.Scripts["lint"])
	}
	for _, dep := range []string{"eslint", "eslint-plugin-react-hooks", "globals"} {
		if pkg.Dev[dep] == "" {
			t.Errorf("package.json does not have %s", dep)
		}
	}
	lint := string(out["frontend/eslint.config.js"])
	for _, rule := range []string{"'no-undef': 'error'", "'no-use-before-define': ['error'", "'react-hooks/rules-of-hooks': 'error'",
		"'no-restricted-globals'", "'words/in-the-table': 'error'", "additionalHooks: '^useLoad$'"} {
		if !strings.Contains(lint, rule) {
			t.Errorf("eslint.config.js does not have %s", rule)
		}
	}
	if !strings.Contains(string(out[".rak/tc.sh"]), `gate "npm run lint" npm-lint "$W/frontend" npm run lint -- --quiet`) {
		t.Error(".rak/tc.sh check does not run the lint")
	}
}

// .rak/frontend.md names what the starter has, where it has it.
func TestTheFrameGuideNamesWhatTheStarterHas(t *testing.T) {
	out := rendered(t)
	guide := strings.Join(strings.Fields(string(out[".rak/frontend.md"])), " ")
	if guide == "" {
		t.Fatal("the template has no .rak/frontend.md")
	}
	for name, file := range map[string]string{
		"useScreen": "components/Layout.jsx", "Sheet": "components/Sheet.jsx", "useToast": "components/Toast.jsx",
		"ActionBar": "components/ActionBar.jsx", "Loaded": "components/States.jsx", "useLoad": "components/States.jsx",
		"ErrorBoundary": "components/ErrorBoundary.jsx", "Icon": "components/Icon.jsx", "LanguagePicker": "components/LanguagePicker.jsx",
		"LanguageList": "components/LanguagePicker.jsx", "ProfileForm": "components/ProfileForm.jsx", "useSaveForm": "components/ProfileForm.jsx",
		"SaveButton": "components/ProfileForm.jsx", "Portal": "components/Sheet.jsx", "useWords": "i18n/language.jsx",
		"usePersonLanguage": "i18n/language.jsx", "hasWord": "i18n/language.jsx", "LANGUAGE_INFO": "i18n/words.js",
		"LANGUAGES": "app.js", "ROUTES_OF": "routes.jsx", "AppProviders": "App.jsx", "--font-scripts": "styles.css",
	} {
		if !strings.Contains(guide, name) {
			t.Errorf(".rak/frontend.md does not name %s", name)
		}
		if !strings.Contains(string(out["frontend/src/"+file]), name) {
			t.Errorf(".rak/frontend.md names %s, which frontend/src/%s does not have", name, file)
		}
	}
	for _, want := range []string{
		"SPEC.md's Language line, its default first", "Never text in JSX: `npm run lint` fails on it",
		"Hindi in Devanagari, Hinglish in Latin letters", "Never read data outside Loaded's children",
		"never window.confirm or alert", "Nothing fixed to the screen (position: fixed) inside a page",
		"routes.test.jsx opens every route of every app", "Never stub a page or skip a route there",
		"## Bringing the frame into an app made before it", "Only when the owner asks",
		"no frontend/src/i18n/", "Step 1 writes the frame into .rak/design-notes.md",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf(".rak/frontend.md does not say %q", want)
		}
	}
	// It is read once a run, before the first UI edit: short.
	if n := len(out[".rak/frontend.md"]); n > 7500 {
		t.Errorf(".rak/frontend.md is %d bytes", n)
	}
}

// Every row of the starter's words table is written in every language the
// table knows, so an app that offers Hindi or Hinglish has them from its
// first build. It needs node.
func TestTheStarterSaysEveryWordInEveryLanguage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	dir := writeOut(t, rendered(t))
	check := `const { LANGUAGE_INFO, WORDS } = await import(process.argv[1]);
const langs = Object.keys(LANGUAGE_INFO);
const gaps = [];
for (const [id, row] of Object.entries(WORDS)) {
  for (const l of langs) if (typeof row[l] !== 'string' || row[l].trim() === '') gaps.push(id + ' has no ' + l);
  if (row.hi && !/[ऀ-ॿ]/.test(row.hi) && !/^[A-Z0-9 ]+$/.test(row.hi)) gaps.push(id + "'s hi is not Devanagari: " + row.hi);
  if (row.hinglish && /[ऀ-ॿ]/.test(row.hinglish)) gaps.push(id + "'s hinglish is not in Latin letters");
}
if (Object.keys(WORDS).length < 40) gaps.push('only ' + Object.keys(WORDS).length + ' rows');
if (gaps.length) { console.log(gaps.join('\n')); process.exit(1); }`
	cmd := exec.Command(node, "--input-type=module", "-e", check, filepath.Join(dir, "frontend", "src", "i18n", "words.js"))
	if said, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("the starter's words table: %v\n%s", err, said)
	}
}
