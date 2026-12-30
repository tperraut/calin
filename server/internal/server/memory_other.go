//go:build !darwin

package server

import (
	"fmt"
	"os"
)

func sharedOnce(pid uint32) (uint64, bool) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	if err != nil {
		return 0, false
	}
	return kbBytes(field(string(data), "Pss"))
}
