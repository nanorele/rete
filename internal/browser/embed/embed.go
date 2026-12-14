package embed

import (
	"errors"
	"strconv"
)

var ErrViewClosed = errors.New("the browser view was closed")

func hexID(v uintptr) string { return "0x" + strconv.FormatUint(uint64(v), 16) }
