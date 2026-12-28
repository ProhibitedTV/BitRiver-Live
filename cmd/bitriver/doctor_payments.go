package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"bitriver-live/internal/service"
)

// Keep payment-only output separate from host diagnostics. In particular,
// never include environment paths, customer IDs, origins or raw file errors.
type paymentReport struct {
	Scope            string   `json:"scope"`
	State            string   `json:"state"`
	OperatorBindings int      `json:"operator_bindings"`
	CreatorBindings  int      `json:"creator_bindings"`
	InactiveBindings int      `json:"inactive_bindings"`
	CreatorSetup     bool     `json:"creator_setup"`
	Guidance         []string `json:"guidance"`
}

func paymentFiles(dir string) (service.BTCPayFiles, error) {
	if dir != "" {
		return service.InspectBTCPayFiles(dir)
	}
	// A checkout may not have a data directory until its first start. Only
	// assume this layout for the stock Compose service and its literal mount.
	compose := defaultComposeFile()
	b, err := os.ReadFile(compose)
	if err != nil || !hasDefaultPaymentMount(string(b)) {
		return service.BTCPayFiles{}, errors.New("cannot confirm the default API mount. Use --data-dir with the existing API data directory")
	}
	dir = filepath.Join(filepath.Dir(compose), "data")
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return service.BTCPayFiles{}, nil
	}
	return service.InspectBTCPayFiles(dir)
}

func hasDefaultPaymentMount(compose string) bool {
	inAPI := false
	for _, line := range strings.Split(compose, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if !strings.HasPrefix(line, "    ") {
			inAPI = strings.TrimRight(line, " \t\r") == "  bitriver-live:"
			continue
		}
		if inAPI && trim == "- ./data:/var/lib/bitriver-live" {
			return true
		}
	}
	return false
}

func checkPaymentFiles(dir string) paymentReport {
	files, err := paymentFiles(dir)
	r := paymentReport{Scope: "local_files_only", State: "invalid"}
	if err != nil {
		r.Guidance = []string{err.Error(), "Resolve the file issue before using payments. Other configured bindings may still be active."}
		return r
	}
	r.OperatorBindings = files.OperatorBindings
	r.CreatorBindings = files.CreatorBindings
	r.InactiveBindings = files.InactiveBindings
	r.CreatorSetup = files.CreatorSetup
	switch {
	case files.OperatorBindings+files.CreatorBindings > 0:
		r.State = "configured"
		r.Guidance = append(r.Guidance, "Verify the recipient, store permissions and settlement on the intended host before live use.")
	case files.CreatorSetup:
		r.State = "setup"
		r.Guidance = append(r.Guidance, "Creator setup is configured. No eligible store bindings were found.")
	default:
		r.State = "off"
		r.Guidance = append(r.Guidance, "BTCPay invoicing is off in these files. Streaming works without a store.")
	}
	if files.VaultPending {
		r.Guidance = append(r.Guidance, "First startup will initialize creator storage. This check created no files.")
	}
	if files.VaultRetained {
		r.Guidance = append(r.Guidance, "Creator storage remains while setup is paused. Review saved links before restoring settings.")
	}
	if files.InactiveBindings > 0 {
		r.Guidance = append(r.Guidance, "Review inactive links. An operator binding takes priority and the server must be on the approved list.")
	}
	if runtime.GOOS == "windows" && (r.State != "off" || files.VaultRetained) {
		r.Guidance = append(r.Guidance, "Check Windows access controls and the permissions seen inside the API mount.")
	}
	return r
}

func runPaymentDoctor(opts doctorOptions, out io.Writer) bool {
	r := checkPaymentFiles(opts.DataDir)
	if opts.JSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return false
		}
	} else {
		fmt.Fprintf(out, "BTCPay invoices (local files only)  %s\n", strings.ToUpper(r.State))
		if r.State == "configured" || r.State == "setup" {
			fmt.Fprintf(out, "Operator bindings %d   Creator bindings %d   Inactive links %d\n", r.OperatorBindings, r.CreatorBindings, r.InactiveBindings)
		}
		for _, line := range r.Guidance {
			fmt.Fprintln(out, line)
		}
		fmt.Fprintln(out, "Live payment status and direct Bitcoin profile addresses are outside this check.")
	}
	return r.State != "invalid"
}
