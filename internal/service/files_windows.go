package service

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"unicode/utf16"
)

func configure(op string, args []string) error {
	const path = `Software\Microsoft\Windows\CurrentVersion\Run`
	const value = "gportless"
	if op == "install" {
		cmd := windows.ComposeCommandLine(args)
		if len(utf16.Encode([]rune(cmd)))+1 > 260 {
			return fmt.Errorf("login command exceeds the Windows Run key limit")
		}
		k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.SetStringValue(value, cmd)
	}
	access := uint32(registry.QUERY_VALUE)
	if op == "uninstall" {
		access = registry.SET_VALUE
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, path, access)
	if err == nil {
		defer k.Close()
		if op == "uninstall" {
			err = k.DeleteValue(value)
		} else {
			_, _, err = k.GetStringValue(value)
		}
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if op == "status" {
		fmt.Printf("Login startup enabled: %t\n", err == nil)
	}
	return nil
}
