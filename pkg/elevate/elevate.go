package elevate

import "errors"

var ErrDenied = errors.New("UAC elevation denied by user")

func Args(base []string, extra ...string) []string {
	args := append([]string{}, base...)
	for _, a := range extra {
		if a == "" || hasArg(args, a) {
			continue
		}
		args = append(args, a)
	}
	return args
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
