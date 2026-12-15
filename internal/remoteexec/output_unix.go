//go:build linux || darwin

package remoteexec

import "bytes"

func decodeLegacyOutput(data []byte) []byte {
	return bytes.ToValidUTF8(data, []byte("�"))
}
