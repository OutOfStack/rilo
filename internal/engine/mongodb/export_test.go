package mongodb

// FirstBatchForTest parses a command and returns it with the size of its first batch.
func FirstBatchForTest(text string, size int) (string, error) {
	command, err := parse(text)
	if err != nil {
		return "", err
	}
	return firstBatch(command, size).String(), nil
}

// WritesForTest parses a command and reports whether read-only mode refuses it.
func WritesForTest(text string) (string, bool, error) {
	command, err := parse(text)
	if err != nil {
		return "", false, err
	}
	return command.String(), writes(command), nil
}
