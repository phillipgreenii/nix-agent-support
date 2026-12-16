package amend

import "os"

// withBodyFile writes text to a fresh file for the duration of fn.
func withBodyFile(text string, fn func(path string) error) error {
	tmp, err := os.CreateTemp("", "support-request-body-*.md")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(text); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return fn(tmp.Name())
}
