// Command reprotar writes a .tar.gz whose bytes depend only on the file names, contents and modes: entries in
// name order, every timestamp the given epoch, no owner, no gzip name or time. The release archives use it so the
// same source and tool pins give the same sha256 on any machine (bsdtar and GNU tar differ in all of these).
//
//	reprotar -epoch SECONDS -o OUT.tar.gz -C DIR NAME
//
// NAME is a directory under DIR; it and everything below it is archived as NAME/... Symlinks are refused.
package main

import (
	"archive/tar"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "reprotar:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fl := flag.NewFlagSet("reprotar", flag.ContinueOnError)
	epoch := fl.Int64("epoch", -1, "modification time of every entry, seconds since 1970 (SOURCE_DATE_EPOCH)")
	outPath := fl.String("o", "", "output .tar.gz")
	dir := fl.String("C", ".", "directory NAME is in")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *epoch < 0 || *outPath == "" || fl.NArg() != 1 {
		return fmt.Errorf("usage: reprotar -epoch SECONDS -o OUT.tar.gz -C DIR NAME")
	}
	out, err := os.Create(*outPath)
	if err != nil {
		return err
	}
	if err := write(out, *dir, fl.Arg(0), time.Unix(*epoch, 0).UTC()); err != nil {
		out.Close()
		os.Remove(*outPath)
		return err
	}
	return out.Close()
}

func write(w io.Writer, dir, name string, mtime time.Time) error {
	var paths []string
	err := filepath.WalkDir(filepath.Join(dir, name), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file or directory", p)
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(paths)
	zw, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(zw)
	for _, rel := range paths {
		fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		h := &tar.Header{Name: rel, Mode: int64(fi.Mode().Perm()), ModTime: mtime, Format: tar.FormatUSTAR}
		if fi.IsDir() {
			h.Name += "/"
			h.Typeflag = tar.TypeDir
		} else {
			h.Typeflag = tar.TypeReg
			h.Size = fi.Size()
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if fi.IsDir() {
			continue
		}
		f, err := os.Open(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return zw.Close()
}
