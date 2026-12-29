package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBufferOutputsPipeOrderAndFlush(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := Deps{Out: f, Err: f}
	flush := bufferOutputs(&d, []string{"tasks"})
	fmt.Fprint(d.Out, "a\n")
	fmt.Fprint(d.Err, "b\n") // flushes a first
	fmt.Fprint(d.Out, "c\n")
	flush()
	got, _ := os.ReadFile(f.Name())
	if string(got) != "a\nb\nc\n" {
		t.Fatalf("order = %q", got)
	}
}

func TestBufferOutputsTimedFlush(t *testing.T) {
	f, _ := os.Create(filepath.Join(t.TempDir(), "out"))
	defer f.Close()
	d := Deps{Out: f}
	flush := bufferOutputs(&d, []string{"tasks"})
	defer flush()
	fmt.Fprint(d.Out, "x")
	time.Sleep(outFlushDelay * 4)
	if got, _ := os.ReadFile(f.Name()); string(got) != "x" {
		t.Fatalf("not streamed: %q", got)
	}
}

func TestBufferOutputsLeavesNonFiles(t *testing.T) {
	var sb strings.Builder
	d := Deps{Out: &sb}
	bufferOutputs(&d, []string{"tasks"})()
	if d.Out != &sb {
		t.Fatal("a non-file writer must stay unwrapped")
	}
}

func BenchmarkSmallWritesBuffered(b *testing.B) {
	for _, buffered := range []bool{false, true} {
		b.Run(fmt.Sprint("buffered=", buffered), func(b *testing.B) {
			f, _ := os.Create(filepath.Join(b.TempDir(), "o"))
			defer f.Close()
			d := Deps{Out: f}
			flush := func() {}
			if buffered {
				flush = bufferOutputs(&d, []string{"tasks"})
			}
			for i := 0; i < b.N; i++ {
				for j := 0; j < 200; j++ {
					fmt.Fprintf(d.Out, "task-%d  P1  open  line\n", j)
				}
			}
			flush()
		})
	}
}

func TestBufferOutputsSkipsStreamingCommands(t *testing.T) {
	f, _ := os.Create(filepath.Join(t.TempDir(), "out"))
	defer f.Close()
	d := Deps{Out: f}
	bufferOutputs(&d, []string{"serve", "--stdio"})()
	if d.Out != f {
		t.Fatal("serve must keep unbuffered output")
	}
}
