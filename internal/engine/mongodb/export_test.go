package mongodb

// WritesForTest parses a command and reports whether read-only mode refuses it.
func WritesForTest(text string) (string, bool, error) {
	command, err := parse(text)
	if err != nil {
		return "", false, err
	}
	return command.String(), writes(command), nil
}
