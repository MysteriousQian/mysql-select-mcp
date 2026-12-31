//go:build windows || standalone

package main

import (
	"errors"
	"io"
)

const managerEnabled = false

func runManager(configStore, io.Reader, io.Writer) error {
	return errors.New("独立版请使用 connections.json")
}
