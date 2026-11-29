package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MohsenParandvar/reployer/internal/errs"
	"gopkg.in/yaml.v3"
)

func nodeFrom(t *testing.T, doc string) *yaml.Node {
	t.Helper()
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(doc), &node); err != nil {
		t.Fatalf("parse yaml: %v", err)
	}
	return &node
}

// imageValue navigates a compose yaml node tree to the image value of the
// given service.
func imageValue(t *testing.T, node *yaml.Node, serviceName string) string {
	t.Helper()
	root := node.Content[0]
	services, err := FindMappingChild(root, "services")
	if err != nil {
		t.Fatalf("find services: %v", err)
	}
	service, err := FindMappingChild(services, serviceName)
	if err != nil {
		t.Fatalf("find service %s: %v", serviceName, err)
	}
	image, err := FindMappingChild(service, "image")
	if err != nil {
		t.Fatalf("find image: %v", err)
	}
	return image.Value
}

func TestSetServiceImage(t *testing.T) {
	tests := []struct {
		name    string
		image   string
		tag     string
		want    string
		wantErr error
	}{
		{name: "bare image name", image: "nginx", tag: "1.25", want: "nginx:1.25"},
		{name: "existing tag", image: "nginx:latest", tag: "1.25", want: "nginx:1.25"},
		{name: "latest tag replaced", image: "nginx:latest", tag: "latest", want: "nginx:latest"},
		{name: "registry with port and no tag", image: "localhost:5000/app", tag: "1.0", want: "localhost:5000/app:1.0"},
		{name: "registry with port and tag", image: "localhost:5000/app:1.0", tag: "2.0", want: "localhost:5000/app:2.0"},
		{name: "ghcr image with tag", image: "ghcr.io/org/app:v1", tag: "v2", want: "ghcr.io/org/app:v2"},
		{name: "ghcr image without tag", image: "ghcr.io/org/app", tag: "v2", want: "ghcr.io/org/app:v2"},
		{name: "docker hub user image", image: "myuser/myimg:v1", tag: "v2", want: "myuser/myimg:v2"},
		{name: "digest image", image: "nginx@sha256:abc123", tag: "latest", wantErr: errs.ErrDigestImageNotSupported},
		{name: "empty image", image: "", tag: "latest", wantErr: errs.ErrEmptyImage},
		{name: "empty tag", image: "nginx:latest", tag: "", wantErr: errs.ErrEmptyTag},
		{name: "whitespace tag", image: "nginx:latest", tag: "   ", wantErr: errs.ErrEmptyTag},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := "services:\n  web:\n    image: \"" + tt.image + "\"\n"
			node := nodeFrom(t, doc)

			err := SetServiceImage(node, "web", tt.tag)
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("SetServiceImage() = nil, want %v", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr.Error()) {
					t.Errorf("SetServiceImage() = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetServiceImage() = %v, want nil", err)
			}
			if got := imageValue(t, node, "web"); got != tt.want {
				t.Errorf("image = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetComposeServices(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docker-compose.yml")
	body := `services:
  web:
    image: nginx:1.25
  db:
    image: postgres:16
    environment:
      POSTGRES_DB: mydb
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	images, err := GetComposeServices(path)
	if err != nil {
		t.Fatalf("GetComposeServices() = %v", err)
	}
	if len(images) != 2 {
		t.Fatalf("images = %v, want 2 entries", images)
	}
	if images["web"] != "nginx:1.25" || images["db"] != "postgres:16" {
		t.Errorf("images = %v", images)
	}

	if _, err := GetComposeServices(filepath.Join(dir, "missing.yml")); err == nil {
		t.Error("expected an error for a missing compose file")
	}
}

func TestSetServiceImageMissingService(t *testing.T) {
	node := nodeFrom(t, "services:\n  db:\n    image: postgres:16\n")

	err := SetServiceImage(node, "web", "1.0")
	if err == nil {
		t.Fatal("expected an error for a missing service")
	}
	if !strings.Contains(err.Error(), errs.ErrKeyNotFound.Error()) {
		t.Errorf("error = %v, want %v", err, errs.ErrKeyNotFound)
	}
}

func TestSetServiceImageNonScalarImage(t *testing.T) {
	node := nodeFrom(t, "services:\n  web:\n    image:\n      name: nginx\n      tag: latest\n")

	err := SetServiceImage(node, "web", "1.0")
	if err == nil {
		t.Fatal("expected an error for a non-scalar image")
	}
	if !strings.Contains(err.Error(), errs.ErrInvalidImageNode.Error()) {
		t.Errorf("error = %v, want %v", err, errs.ErrInvalidImageNode)
	}
}

const composeWithComments = `# top-level comment
services:
  # web is the frontend
  web:
    image: nginx:latest # pinned on purpose
    ports:
      - "8080:80"
  # db is the database
  db:
    image: postgres:16
    environment:
      POSTGRES_DB: mydb
`

// TestChangeServiceTagPreservesCommentsAndOrder proves the yaml.Node
// round-trip keeps comments, key ordering and unrelated services intact,
// while backing up the original and preserving its permissions.
func TestChangeServiceTagPreservesCommentsAndOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(path, []byte(composeWithComments), 0o640); err != nil {
		t.Fatal(err)
	}

	if err := ChangeServiceTag(path, "web", "1.25"); err != nil {
		t.Fatalf("ChangeServiceTag() = %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(got)

	for _, want := range []string{
		"# top-level comment",
		"# web is the frontend",
		"image: nginx:1.25 # pinned on purpose",
		"# db is the database",
		"image: postgres:16",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("output lost %q:\n%s", want, content)
		}
	}

	// Service ordering must survive.
	webIdx := strings.Index(content, "\n  web:")
	dbIdx := strings.Index(content, "\n  db:")
	if webIdx == -1 || dbIdx == -1 || webIdx > dbIdx {
		t.Errorf("service ordering changed:\n%s", content)
	}

	// Original permissions must be preserved.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o640 {
		t.Errorf("permissions = %o, want 640", perm)
	}

	// The backup must contain the original content.
	backup, err := os.ReadFile(path + ".backup")
	if err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if string(backup) != composeWithComments {
		t.Errorf("backup does not contain the original file:\n%s", backup)
	}

	// No temp files must be left behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

// TestChangeServiceTagErrorLeavesFileUntouched verifies a failed edit does
// not create a backup or temp file and keeps the original content.
func TestChangeServiceTagErrorLeavesFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docker-compose.yml")
	if err := os.WriteFile(path, []byte(composeWithComments), 0o644); err != nil {
		t.Fatal(err)
	}

	err := ChangeServiceTag(path, "no-such-service", "1.0")
	if err == nil {
		t.Fatal("expected an error for a missing service")
	}
	if !strings.Contains(err.Error(), errs.ErrKeyNotFound.Error()) {
		t.Errorf("error = %v, want %v", err, errs.ErrKeyNotFound)
	}

	got, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if string(got) != composeWithComments {
		t.Errorf("original file was modified:\n%s", got)
	}
	if _, serr := os.Stat(path + ".backup"); serr == nil {
		t.Error("backup must not be created when the edit fails")
	}
	entries, rerr := os.ReadDir(dir)
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temp file left behind after failure: %s", e.Name())
		}
	}
}
