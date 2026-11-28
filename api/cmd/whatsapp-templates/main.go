// Command whatsapp-templates prints what submits RAK's WhatsApp templates to
// Meta through Fast2SMS (docs/plans/whatsapp.md): the updates RAK sends a
// person outside WhatsApp's 24 hours, each a template Meta approves first.
//
//	cd api && GOWORK=off go run ./cmd/whatsapp-templates
//
// It prints a curl command a template, for Fast2SMS's "Create Text Template"
// (POST /dev/whatsapp/v26.0/{waba_id}/message_templates). The commands read
// the key and the account's WhatsApp Business Account ID from the shell they
// are run in, $FAST2SMS_API_KEY and $WABA_ID: nothing secret is printed.
// With -json, the bodies alone, one a line.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/og-inframan/rak/api/internal/whatsapp"
)

func main() {
	asJSON := flag.Bool("json", false, "print each template's body alone, one a line")
	language := flag.String("language", "en", "the language the templates are in (RAK_WHATSAPP_TEMPLATE_LANGUAGE)")
	flag.Parse()
	for _, t := range whatsapp.Templates {
		body, err := json.Marshal(t.Submission(*language))
		if err != nil {
			fmt.Fprintln(os.Stderr, "whatsapp-templates:", err)
			os.Exit(1)
		}
		if *asJSON {
			fmt.Println(string(body))
			continue
		}
		fmt.Printf("# %s (%s)\n", t.Name, t.Category)
		fmt.Printf("curl -sS -X POST \"%s/dev/whatsapp/%s/$WABA_ID/message_templates\" \\\n", whatsapp.Fast2SMSURL, whatsapp.GraphVersion)
		fmt.Println(`  -H "Authorization: $FAST2SMS_API_KEY" -H "Content-Type: application/json" \`)
		fmt.Printf("  --data-binary %s\n\n", shellQuote(string(body)))
	}
}

// shellQuote quotes s for a POSIX shell, in single quotes.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
