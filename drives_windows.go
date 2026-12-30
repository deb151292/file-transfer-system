package main

import "syscall"

func drives() []string {
	mask, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetLogicalDrives").Call()
	var result []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			result = append(result, string(rune('A'+i))+":\\")
		}
	}
	return result
}
