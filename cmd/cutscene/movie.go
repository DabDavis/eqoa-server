package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/cutscene"
)

type movieOptions struct {
	client, arena string
	zone          int
}

func (m movieOptions) render(s *cutscene.Scene, out string) error {
	if m.arena == "" || m.zone < 0 || !strings.EqualFold(filepath.Ext(out), ".png") {
		return fmt.Errorf("use -arena WORLD20.ESF -zone 0 and a .png output with -render")
	}
	temp, err := os.CreateTemp(filepath.Dir(out), ".cutscene-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err := temp.Close(); err != nil {
		return err
	}
	// A regular input handle remains valid when the Windows GUI client attaches to its console.
	source, err := os.CreateTemp(filepath.Dir(out), ".cutscene-*.bin")
	if err != nil {
		return err
	}
	defer os.Remove(source.Name())
	defer source.Close()
	if _, err := source.Write(s.Append(nil)); err != nil {
		return err
	}
	run := func(backend string) error {
		if _, err := source.Seek(0, 0); err != nil {
			return err
		}
		cmd := exec.Command(m.client, "cutscene-preview", m.arena, strconv.Itoa(m.zone), temp.Name())
		cmd.Stdin = source
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if backend != "" {
			cmd.Env = append(os.Environ(), "WGPU_BACKEND="+backend)
		}
		return cmd.Run()
	}
	err = run("")
	// Some Windows drivers exit the offscreen process during adapter creation.
	// Keep an explicit backend choice and regular client diagnostics intact.
	if failure, ok := err.(*exec.ExitError); ok && runtime.GOOS == "windows" && failure.ExitCode() != 1 && os.Getenv("WGPU_BACKEND") == "" {
		fmt.Fprintln(os.Stderr, "The graphics driver stopped the preview. Retrying with OpenGL.")
		err = run("gl")
	}
	if err != nil {
		return fmt.Errorf("native cutscene preview: %w", err)
	}
	if err := os.Rename(temp.Name(), out); err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}
