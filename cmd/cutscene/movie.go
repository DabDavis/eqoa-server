package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/eqoa/server/internal/cutscene"
)

type movieOptions struct {
	client, arena string
	zone          int
	preset        string
	footage       string
	actor         string
}

func (m movieOptions) render(s *cutscene.Scene, out string) error {
	if m.arena == "" || m.zone < 0 || !strings.EqualFold(filepath.Ext(out), ".png") {
		return fmt.Errorf("use -arena WORLD20.ESF -zone 0 and a .png output with -render")
	}
	if m.preset != "ultra" && m.preset != "current" {
		return fmt.Errorf("-preset must be ultra or current")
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
	if _, err := source.Seek(0, 0); err != nil {
		return err
	}
	args := []string{"cutscene-preview", m.arena, strconv.Itoa(m.zone), temp.Name(), m.preset}
	if m.actor != "" {
		args = append(args, m.actor)
	}
	cmd := exec.Command(m.client, args...)
	cmd.Stdin = source
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("native cutscene preview: %w", err)
	}
	if err := os.Rename(temp.Name(), out); err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}
