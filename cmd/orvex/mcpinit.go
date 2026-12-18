package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/plugin/examples"
)

func (d *devMCP) initFlow(template string) (any, error) {
	var file string
	switch template {
	case "parallel", "autonomous":
		file = template + ".bpmn"
	case "solo", "bugfix", "review", "custom":
		file = template + ".yaml"
	default:
		return nil, errors.New("choose solo, parallel, autonomous, bugfix, review or custom")
	}
	content, err := examples.Files.ReadFile(file)
	if err != nil {
		return nil, err
	}
	def := engine.Definition{Format: filepath.Ext(file), Source: string(content)}
	if _, err := def.Check(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err = root.Mkdir("flows", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat("flows")
	if err != nil || !info.IsDir() {
		return nil, errors.New("flows must be a directory inside this project, not a symlink")
	}
	path := filepath.Join("flows", file)
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	created := err == nil
	if errors.Is(err, os.ErrExist) {
		info, e := root.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() != int64(len(content)) {
			return nil, fmt.Errorf("%s exists, left unchanged", path)
		}
		existing, e := os.ReadFile(filepath.Join(d.root, path))
		if e != nil || !bytes.Equal(existing, content) {
			return nil, fmt.Errorf("%s differs, left unchanged", path)
		}
	} else if err != nil {
		return nil, err
	} else {
		_, err = f.Write(content)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
	}
	result := object{"file": path, "created": created, "next": "review and commit the template before /orvex:run " + path}
	if _, err := devkit.Head(d.root); err != nil {
		result["warning"] = "Initialize Git and make a first commit before using worktrees."
	}
	return result, nil
}
