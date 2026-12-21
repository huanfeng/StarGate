package service

import (
	"encoding/binary"
	"fmt"
	"unsafe"
)

// foreignListeners returns "name (PID n)" for every process other than
// ownPID that listens on the TCP port (any address).
func foreignListeners(port int, ownPID int) []string {
	tableMu.Lock()
	defer tableMu.Unlock()
	pids := map[uint32]bool{}
	read := func(family uintptr, rowSize, stateOff, portOff, pidOff int) {
		size := uint32(64 * 1024)
		for i := 0; i < 4; i++ {
			buf := make([]byte, size)
			r, _, _ := procGetTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, family, tcpTableOwnerPidAll, 0)
			if r == 122 {
				size += 32 * 1024
				continue
			}
			if r != 0 {
				return
			}
			n := int(binary.LittleEndian.Uint32(buf))
			for k := 0; k < n; k++ {
				row := buf[4+k*rowSize:]
				if len(row) < rowSize {
					return
				}
				if binary.LittleEndian.Uint32(row[stateOff:]) != 2 { // MIB_TCP_STATE_LISTEN
					continue
				}
				if int(uint32(row[portOff])<<8|uint32(row[portOff+1])) == port {
					pids[binary.LittleEndian.Uint32(row[pidOff:])] = true
				}
			}
			return
		}
	}
	read(2, 24, 0, 8, 20)    // MIB_TCPROW_OWNER_PID
	read(23, 56, 48, 20, 52) // MIB_TCP6ROW_OWNER_PID
	var out []string
	for pid := range pids {
		if int(pid) == ownPID {
			continue
		}
		name := pidName(pid)
		if name == "" {
			name = "未知进程"
		}
		out = append(out, fmt.Sprintf("%s (PID %d)", name, pid))
	}
	return out
}
