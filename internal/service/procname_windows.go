package service

import (
	"encoding/binary"
	"net"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Looks up which local process owns a connection's source port, using the
// OS TCP/UDP tables. Done when the access-log line arrives, while the socket
// still exists; very short-lived connections can be missed.

var (
	iphlpapi        = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetTCPTable = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetUDPTable = iphlpapi.NewProc("GetExtendedUdpTable")
	tableMu         sync.Mutex
	tablePorts      = map[string]uint32{} // "tcp:port" -> pid
	tableAt         time.Time
	pidNames        = map[uint32]string{}
	pidNamesAt      = map[uint32]time.Time{}
)

const (
	tcpTableOwnerPidAll = 5
	udpTableOwnerPid    = 1
)

func readTable(proc *windows.LazyProc, class uintptr, family uintptr, rowSize int, portOff int, pidOff int, prefix string, out map[string]uint32) {
	size := uint32(32 * 1024)
	for i := 0; i < 4; i++ {
		buf := make([]byte, size)
		var r uintptr
		if proc == procGetTCPTable {
			r, _, _ = proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		} else {
			r, _, _ = proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		}
		if r == 122 { // ERROR_INSUFFICIENT_BUFFER
			size += 16 * 1024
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
			port := uint32(row[portOff])<<8 | uint32(row[portOff+1]) // network byte order
			pid := binary.LittleEndian.Uint32(row[pidOff:])
			out[prefix+strconv.Itoa(int(port))] = pid
		}
		return
	}
}

func refreshTable() {
	m := map[string]uint32{}
	// MIB_TCPROW_OWNER_PID: state, laddr, lport, raddr, rport, pid (24 bytes)
	readTable(procGetTCPTable, tcpTableOwnerPidAll, 2, 24, 8, 20, "tcp:", m)
	// MIB_TCP6ROW_OWNER_PID: laddr[16], scope, lport, raddr[16], scope, rport, state, pid (56 bytes)
	readTable(procGetTCPTable, tcpTableOwnerPidAll, 23, 56, 20, 52, "tcp:", m)
	// MIB_UDPROW_OWNER_PID: laddr, lport, pid (12 bytes)
	readTable(procGetUDPTable, udpTableOwnerPid, 2, 12, 4, 8, "udp:", m)
	// MIB_UDP6ROW_OWNER_PID: laddr[16], scope, lport, pid (28 bytes)
	readTable(procGetUDPTable, udpTableOwnerPid, 23, 28, 20, 24, "udp:", m)
	tablePorts, tableAt = m, time.Now()
}

func pidName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	if n, ok := pidNames[pid]; ok && time.Since(pidNamesAt[pid]) < time.Minute {
		return n
	}
	name := ""
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid); err == nil {
		buf := make([]uint16, 1024)
		l := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &l) == nil {
			name = filepath.Base(windows.UTF16ToString(buf[:l]))
		}
		windows.CloseHandle(h)
	}
	if name == "" && pid == 4 {
		name = "System"
	}
	pidNames[pid], pidNamesAt[pid] = name, time.Now()
	return name
}

func lookupProcess(network, src string) string {
	_, ps, err := net.SplitHostPort(src)
	if err != nil {
		return ""
	}
	key := network + ":" + ps
	tableMu.Lock()
	defer tableMu.Unlock()
	if pid, ok := tablePorts[key]; ok && time.Since(tableAt) < 2*time.Second {
		return pidName(pid)
	}
	if time.Since(tableAt) > 150*time.Millisecond {
		refreshTable()
	}
	return pidName(tablePorts[key])
}
