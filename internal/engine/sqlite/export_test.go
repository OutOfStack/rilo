package sqlite

// ReadOnlyForTest reports whether SQLite itself opened the file without write access.
func ReadOnlyForTest(c *Conn) bool {
	readOnly, _ := c.db.ReadOnly(mainSchema)
	return readOnly
}
