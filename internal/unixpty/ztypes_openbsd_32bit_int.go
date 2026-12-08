//go:build openbsd
// +build openbsd

package unixpty

type ptmget struct {
	Cfd int32
	Sfd int32
	Cn  [16]int8
	Sn  [16]int8
}

const ioctlPTMGET = 0x40287401
