package term

// #include <stdlib.h>
import "C"

import (
	"os"

	"golang.org/x/sys/unix"
)

func openPTY() (master, slave *os.File, err error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	master = os.NewFile(uintptr(fd), "/dev/ptmx")
	var name [128]C.char
	result, err := C.grantpt(C.int(fd))
	if result == 0 {
		result, err = C.unlockpt(C.int(fd))
	}
	if result == 0 {
		result, err = C.ptsname_r(C.int(fd), &name[0], C.size_t(len(name)))
	}
	if result == 0 {
		slave, err = os.OpenFile(C.GoString(&name[0]), os.O_RDWR|unix.O_NOCTTY, 0)
	}
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}
