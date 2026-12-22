package ports

// WriteNotSent marks a patch error that happened before the Patch
// request was sent. The ResourceVersion the caller passed is still
// current: this call did not modify the object.
type WriteNotSent struct{ Err error }

func (e *WriteNotSent) Error() string {
	if e == nil || e.Err == nil {
		return "patch was not sent"
	}
	return e.Err.Error()
}

func (e *WriteNotSent) Unwrap() error { return e.Err }
