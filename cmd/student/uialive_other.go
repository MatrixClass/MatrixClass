//go:build !windows

package main

import "github.com/egoist/mygo"

func setUIWindow(*mygo.Window) {}

func uiResponsive() bool { return true }
