//go:build !linux && !darwin

package hostagent

func detectVirtualization() (string, string) { return "", "" }
