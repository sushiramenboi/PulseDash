package tui

import "syscall"

const getAttr = syscall.TCGETS
const setAttr = syscall.TCSETS
