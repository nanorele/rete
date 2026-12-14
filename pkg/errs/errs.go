package errs

type wrapped struct {
	text string
	err  error
}

func (e *wrapped) Error() string { return e.text }

func (e *wrapped) Unwrap() error { return e.err }

func New(text string, err error) error { return &wrapped{text: text, err: err} }

func Wrap(prefix string, err error) error {
	if err == nil {
		return &wrapped{text: prefix}
	}
	return &wrapped{text: prefix + ": " + err.Error(), err: err}
}
