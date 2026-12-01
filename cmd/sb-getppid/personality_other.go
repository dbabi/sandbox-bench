//go:build !linux

package main

const sysPersonality = 0 // the helper runs in Linux sandboxes; elsewhere it only builds
