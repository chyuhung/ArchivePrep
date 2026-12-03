//go:build !windows

package main

import "fmt"

func runWebviewGUI() error {
	return fmt.Errorf("本程序仅支持 Windows")
}
