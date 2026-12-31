//go:build !linux

package main

import "errors"

func wallSupported() error { return errors.New("only Linux's Landlock is used") }

func raiseWall(string) error { return wallSupported() }
