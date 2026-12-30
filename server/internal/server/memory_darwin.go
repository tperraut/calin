package server

// #include <libproc.h>
import "C"

import "unsafe"

func sharedOnce(pid uint32) (uint64, bool) {
	var usage C.struct_rusage_info_v0
	if C.proc_pid_rusage(C.int(pid), C.RUSAGE_INFO_V0, (*C.rusage_info_t)(unsafe.Pointer(&usage))) != 0 {
		return 0, false
	}
	return uint64(usage.ri_phys_footprint), true
}
