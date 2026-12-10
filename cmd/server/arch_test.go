package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestProductionDependencies(t *testing.T) {
	const module = "github.com/sayafx/moonpsalms-go"
	command := exec.CommandContext(t.Context(), "go", "list", "-json", "./cmd/...", "./internal/...")
	command.Dir = "../.."
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("go list: got %v (%s), want success", err, stderr.String())
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	checked := 0
	for {
		var pkg struct {
			ImportPath string
			Imports    []string
			Deps       []string
		}
		if err := decoder.Decode(&pkg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("decode go list: got %v, want package JSON", err)
		}
		checked++
		t.Run(strings.TrimPrefix(pkg.ImportPath, module+"/"), func(t *testing.T) {
			within := func(path, root string) bool {
				return path == module+"/"+root || strings.HasPrefix(path, module+"/"+root+"/")
			}
			for _, dep := range pkg.Deps {
				if within(pkg.ImportPath, "internal/metadata") && (within(dep, "internal/store") || within(dep, "internal/objstore")) {
					t.Errorf("production dependency: %s transitively imports forbidden %s", pkg.ImportPath, dep)
				}
				if within(pkg.ImportPath, "cmd/server") && within(dep, "internal/importer") {
					t.Errorf("production dependency: %s transitively imports forbidden %s", pkg.ImportPath, dep)
				}
				for _, root := range []string{"works", "auth", "media", "metadata", "store", "objstore"} {
					if within(pkg.ImportPath, "internal/"+root) && (dep == "github.com/gin-gonic/gin" || within(dep, "internal/httpapi")) {
						t.Errorf("production dependency: %s transitively imports forbidden %s", pkg.ImportPath, dep)
					}
				}
			}
			if (within(pkg.ImportPath, "internal/works") || within(pkg.ImportPath, "internal/store")) && slices.Contains(pkg.Imports, "net/http") {
				t.Errorf("production import: %s directly imports forbidden net/http", pkg.ImportPath)
			}
			if within(pkg.ImportPath, "internal/httpapi") || within(pkg.ImportPath, "internal/importer") {
				for _, imported := range pkg.Imports {
					if within(imported, "internal/store") {
						t.Errorf("production import: %s directly imports forbidden %s", pkg.ImportPath, imported)
					}
				}
			}
		})
	}
	if checked == 0 {
		t.Fatal("go list packages: got 0, want at least 1")
	}
}
