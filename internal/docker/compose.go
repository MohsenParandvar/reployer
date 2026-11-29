package docker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/MohsenParandvar/reployer/internal/errs"
	"github.com/docker/go-sdk/container"
	"gopkg.in/yaml.v3"
)

type ComposeService struct {
	Image string `yaml:"image"`
}

type ComposeFile struct {
	Services map[string]ComposeService `yaml:"services"`
}

func GetContainerID(ctx context.Context, composeFilePath string, serviceName string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", "compose", "-f", composeFilePath, "ps", "-q", serviceName)
	id, err := cmd.Output()

	if err != nil {
		return "", errs.ErrCantGetContainerId
	}

	idString := strings.TrimSpace(string(id))
	if idString == "" {
		return "", errs.ErrCantGetContainerId
	}

	return idString, nil
}

func CheckContainerHealth(ctx context.Context, ComposeFile string, serviceName string) (string, error) {
	containerId, err := GetContainerID(ctx, ComposeFile, serviceName)

	if err != nil {
		return "", err
	}

	ctr, err := container.FromID(ctx, nil, containerId)

	if err != nil {
		return "", err
	}

	state, err := ctr.State(ctx)

	if err != nil {
		return "", err
	}

	return string(state.Status), nil
}

func GetComposeServices(composeFilePath string) (map[string]string, error) {
	file, err := os.ReadFile(composeFilePath)

	if err != nil {
		return nil, err
	}

	var compose ComposeFile
	if err := yaml.Unmarshal(file, &compose); err != nil {
		return nil, err
	}

	images := make(map[string]string)
	for service, config := range compose.Services {
		images[service] = config.Image
	}

	return images, nil
}

func ChangeServiceTag(composeFilePath string, serviceName string, tag string) error {
	file, err := os.ReadFile(composeFilePath)
	if err != nil {
		return err
	}

	info, err := os.Stat(composeFilePath)
	if err != nil {
		return err
	}

	var node yaml.Node
	if err := yaml.Unmarshal(file, &node); err != nil {
		return err
	}

	if err := SetServiceImage(&node, serviceName, tag); err != nil {
		return err
	}

	// Encode the new content into a temp file in the same directory.
	tempFilePath, err := writeTempFile(composeFilePath, &node, info.Mode().Perm())
	if err != nil {
		return err
	}

	// Copy the original bytes to a backup temp file, fsync, then atomically
	// rename it to <file>.backup. This ensures the original exists at every
	// instant, even if the final rename below fails.
	// Use a temp name ending in .tmp so .gitignore's *.tmp pattern matches.
	backupFile, err := os.CreateTemp(filepath.Dir(composeFilePath), filepath.Base(composeFilePath)+".backup.*.tmp")
	if err != nil {
		os.Remove(tempFilePath)
		return err
	}
	backupActualPath := backupFile.Name()

	// Write the original content to the backup.
	if _, err := backupFile.Write(file); err != nil {
		backupFile.Close()
		os.Remove(tempFilePath)
		os.Remove(backupActualPath)
		return fmt.Errorf("copy original to backup: %w", err)
	}
	// Set permissions to match the original file.
	if err := backupFile.Chmod(info.Mode().Perm()); err != nil {
		backupFile.Close()
		os.Remove(tempFilePath)
		os.Remove(backupActualPath)
		return fmt.Errorf("chmod backup: %w", err)
	}
	// Fsync the backup file and its directory.
	if err := backupFile.Sync(); err != nil {
		backupFile.Close()
		os.Remove(tempFilePath)
		os.Remove(backupActualPath)
		return fmt.Errorf("fsync backup: %w", err)
	}
	if err := backupFile.Close(); err != nil {
		os.Remove(tempFilePath)
		os.Remove(backupActualPath)
		return fmt.Errorf("close backup: %w", err)
	}
	// Fsync the directory for durability (best-effort; ignore error if not supported).
	if err := fsyncDir(filepath.Dir(composeFilePath)); err != nil {
		// Directory fsync is best-effort; do not abort the edit if it fails.
	}
	// Atomically rename the backup over any existing .backup.
	// The temp name ends in .tmp, matching .gitignore's *.tmp pattern.
	if err := os.Rename(backupActualPath, composeFilePath+".backup"); err != nil {
		// The original file is preserved; no rollback needed since the backup
		// was already atomically renamed. Remove temp files and return error.
		os.Remove(tempFilePath)
		return err
	}

	// Atomically rename the new temp file over the original.
	if err := os.Rename(tempFilePath, composeFilePath); err != nil {
		// The original is preserved (the backup exists), no rollback needed.
		// Remove temp files and return the error.
		os.Remove(tempFilePath)
		return err
	}

	// Clean up the backup temp path (no-op since it was already renamed).
	os.Remove(backupActualPath)
	return nil
}

// fsyncDir fsyncs the directory containing the given path, ensuring
// directory metadata is durable on disk before we proceed with renames.
func fsyncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// writeTempFile encodes node into a new temp file next to path, using the
// given permissions, and returns the temp file's path. The file is closed
// before returning; on any error it is closed and removed.
func writeTempFile(path string, node *yaml.Node, perm os.FileMode) (string, error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()

	// Close and remove the temp file on every error path. The second
	// Close after a successful explicit Close is a harmless no-op.
	committed := false
	defer func() {
		tmp.Close()
		if !committed {
			os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		return "", err
	}

	encoder := yaml.NewEncoder(tmp)
	encoder.SetIndent(2)
	if err := encoder.Encode(node); err != nil {
		encoder.Close()
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}

	// fsync before rename so the new file is durable on disk.
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	committed = true
	return tmpPath, nil
}

func SetServiceImage(node *yaml.Node, serviceName string, tag string) error {
	if node == nil || len(node.Content) == 0 {
		return errs.ErrEmptyYamlFile
	}

	root := node.Content[0]
	services, err := FindMappingChild(root, "services")
	if err != nil {
		return err
	}

	if services.Kind != yaml.MappingNode {
		return errs.ErrNotMappingNode
	}

	service, err := FindMappingChild(services, serviceName)
	if err != nil {
		return err
	}

	if service.Kind != yaml.MappingNode {
		return errs.ErrNotMappingNode
	}

	image, err := FindMappingChild(service, "image")
	if err != nil {
		return err
	}

	if image.Kind != yaml.ScalarNode {
		return errs.ErrInvalidImageNode
	}

	image.Value = strings.TrimSpace(image.Value)

	if image.Value == "" {
		return errs.ErrEmptyImage
	}

	// image digest is not supported
	if strings.Contains(image.Value, "@") {
		return errs.ErrDigestImageNotSupported
	}

	tag = strings.TrimSpace(tag)
	if tag == "" {
		return errs.ErrEmptyTag
	}

	// Only a ':' after the last '/' starts a tag; a ':' before it belongs
	// to a registry with a port (e.g. localhost:5000/app).
	base := image.Value
	if i := strings.LastIndex(image.Value, ":"); i > strings.LastIndex(image.Value, "/") {
		base = image.Value[:i]
	}

	image.Kind = yaml.ScalarNode
	image.Tag = "!!str"
	image.Value = base + ":" + tag

	return nil
}

func FindMappingChild(node *yaml.Node, key string) (*yaml.Node, error) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, errs.ErrNotMappingNode
	}

	for i := 0; i < len(node.Content); i += 2 {
		k := node.Content[i]
		v := node.Content[i+1]
		if k.Value == key {
			return v, nil
		}
	}

	return nil, errs.ErrKeyNotFound
}
