package core

// ClonePtr copies an optional scalar so a caller cannot change a stored value.
func ClonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return new(*p)
}
