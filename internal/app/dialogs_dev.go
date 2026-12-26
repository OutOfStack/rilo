//go:build dev

package app

import (
	"errors"
	"os"
	"strings"
)

// The UI tests cannot click native dialogs. RILO_TEST_DIALOG names a file holding
// the path to "pick". Release builds leave this file out.
func init() {
	answer := os.Getenv("RILO_TEST_DIALOG")
	if answer == "" {
		return
	}
	pick := func() (string, error) {
		data, err := os.ReadFile(answer) //nolint:gosec // The UI tests set this path.
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return strings.TrimSpace(string(data)), err
	}
	testDialogs = fileDialogs{
		folder:  pick,
		save:    func(string) (string, error) { return pick() },
		openCSV: pick,
		// Approve and record the question so a test can check it.
		confirm: func(title, message string) (bool, error) {
			err := os.WriteFile(answer+".asked", []byte(title+"\n"+message), 0600) //nolint:gosec // The UI tests set this path.
			return err == nil, err
		},
	}
}
