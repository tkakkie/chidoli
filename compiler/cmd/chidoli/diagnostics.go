package main

import "io"

type compilerDiagnostics struct {
	io.Writer
	written bool
}

func (w *compilerDiagnostics) Write(b []byte) (int, error) {
	w.written = true
	return w.Writer.Write(b)
}
