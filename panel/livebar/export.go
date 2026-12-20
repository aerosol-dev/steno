//go:build linux

package main

/*
#include "barui.h"
*/
import "C"

import (
	"steno/panel/bar"
)

var appController *bar.Controller

//export goBarUIQuit
func goBarUIQuit() {
	if appController != nil {
		appController.Quit()
	}
}
