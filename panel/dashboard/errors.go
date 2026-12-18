package main

import "fmt"

func errString(s string) error             { return fmt.Errorf("%s", s) }
func errWrap(what string, err error) error { return fmt.Errorf("%s: %w", what, err) }
