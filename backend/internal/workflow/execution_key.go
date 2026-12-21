package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// StableNodeExecutionKey identifies a logical side effect across retries and recovery.
func StableNodeExecutionKey(runID, nodeID string, generation int64) string {
	// Keep the original byte layout across retries, including signed generations.
	const prefix = "aetherflow/node/"
	var buf [192]byte
	input := buf[:0]
	if size := len(prefix) + len(runID) + len(nodeID) + 2 + 20; size > cap(input) {
		input = make([]byte, 0, size)
	}
	input = append(input, prefix...)
	input = append(input, runID...)
	input = append(input, '/')
	input = append(input, nodeID...)
	input = append(input, '/')
	input = strconv.AppendInt(input, generation, 10)

	digest := sha256.Sum256(input)
	var key [len("af_") + 2*sha256.Size]byte
	copy(key[:], "af_")
	hex.Encode(key[len("af_"):], digest[:])
	return string(key[:])
}
