package convert

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func compressWithExternalTool(format CompressFormat, source compressSource, archivePath, workDir, dstAbs string, cfg compressOptions) error {
	toolKind := "7z"
	if format == CompressRAR {
		toolKind = "rar"
	}
	binary, err := findCompressor(toolKind, cfg.compressorPath)
	if err != nil {
		return err
	}

	inputDir, inputArg, err := prepareExternalInput(source, source.name, workDir, dstAbs)
	if err != nil {
		return err
	}
	args := buildExternalCompressArgs(format, archivePath, inputArg, cfg.password)

	runner := cfg.commandRunner
	if runner == nil {
		runner = runExternalCommand
	}
	if err := runner(binary, inputDir, args); err != nil {
		return fmt.Errorf("%s compression failed: %w", format, err)
	}

	info, err := os.Stat(archivePath)
	if err != nil {
		return fmt.Errorf("stat generated %s archive: %w", format, err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("%s compressor produced an empty archive", format)
	}
	return nil
}

func buildExternalCompressArgs(format CompressFormat, archivePath, inputArg, password string) []string {
	if format == CompressRAR {
		args := []string{"a", "-r", "-y", "-idq"}
		if password != "" {
			args = append(args, "-hp"+password)
		}
		return append(args, archivePath, inputArg)
	}

	args := []string{"a", "-t" + string(format), "-y", "-bd", "-bso0", "-bsp0"}
	if password != "" {
		args = append(args, "-p"+password)
		if format == Compress7Z {
			args = append(args, "-mhe=on")
		} else {
			args = append(args, "-mem=AES256")
		}
	}
	return append(args, archivePath, inputArg)
}

func findCompressor(kind, explicitPath string) (string, error) {
	if explicitPath != "" {
		resolved, err := resolveCompressorPath(explicitPath)
		if err != nil {
			return "", fmt.Errorf("%w: %s", ErrCompressToolNotFound, explicitPath)
		}
		return resolved, nil
	}

	candidates := make([]string, 0, 8)
	if kind == "rar" {
		candidates = append(candidates, "rar")
		candidates = append(candidates, windowsToolCandidates("WinRAR", "Rar.exe")...)
	} else {
		candidates = append(candidates, "7z", "7za", "7zr")
		candidates = append(candidates, windowsToolCandidates("7-Zip", "7z.exe")...)
	}

	for _, candidate := range candidates {
		if resolved, err := resolveCompressorPath(candidate); err == nil {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("%w: %s; install it or configure WithCompressorPath", ErrCompressToolNotFound, kind)
}

func windowsToolCandidates(dirName, exeName string) []string {
	roots := []struct {
		env      string
		children []string
	}{
		{env: "ProgramFiles"},
		{env: "ProgramFiles(x86)"},
		{env: "LOCALAPPDATA", children: []string{"Programs"}},
	}
	candidates := make([]string, 0, len(roots))
	for _, root := range roots {
		base := os.Getenv(root.env)
		if base == "" {
			continue
		}
		parts := append([]string{base}, root.children...)
		parts = append(parts, dirName, exeName)
		candidates = append(candidates, filepath.Join(parts...))
	}
	return candidates
}

func resolveCompressorPath(candidate string) (string, error) {
	if candidate == "" {
		return "", errors.New("empty compressor path")
	}
	if strings.ContainsAny(candidate, `/\`) || filepath.VolumeName(candidate) != "" {
		return resolveExplicitCompressorPath(candidate)
	}
	if resolved, err := exec.LookPath(candidate); err == nil {
		return resolved, nil
	}
	// os.Args[0] 等相对路径在当前目录存在时也可作为显式测试/自定义可执行文件。
	if resolved, err := resolveExplicitCompressorPath(candidate); err == nil {
		return resolved, nil
	}
	return "", exec.ErrNotFound
}

func resolveExplicitCompressorPath(candidate string) (string, error) {
	absPath, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory", candidate)
	}
	return absPath, nil
}

func runExternalCommand(binary, dir string, args []string) error {
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	message := strings.TrimSpace(string(output))
	if message == "" {
		return fmt.Errorf("execute %s: %w", filepath.Base(binary), err)
	}
	return fmt.Errorf("execute %s: %w: %s", filepath.Base(binary), err, message)
}

func prepareExternalInput(source compressSource, archiveName, workDir, dstAbs string) (string, string, error) {
	if source.isData {
		stageRoot := filepath.Join(workDir, "input")
		target := filepath.Join(stageRoot, filepath.FromSlash(archiveName))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return "", "", fmt.Errorf("create external input directory: %w", err)
		}
		if err := os.WriteFile(target, source.data, 0644); err != nil {
			return "", "", fmt.Errorf("stage string content: %w", err)
		}
		return stageRoot, filepath.FromSlash(archiveName), nil
	}

	baseName := filepath.Base(source.path)
	if archiveName == baseName {
		if !source.isDir {
			return filepath.Dir(source.path), baseName, nil
		}
		if !pathWithin(dstAbs, source.path) {
			return filepath.Dir(source.path), baseName, nil
		}
	}

	entries, err := collectCompressEntries(source, dstAbs)
	if err != nil {
		return "", "", err
	}
	stageRoot := filepath.Join(workDir, "input")
	if err := stageArchiveEntries(stageRoot, entries); err != nil {
		return "", "", err
	}
	return stageRoot, filepath.FromSlash(archiveName), nil
}

func stageArchiveEntries(stageRoot string, entries []archiveEntry) error {
	for _, entry := range entries {
		target := filepath.Join(stageRoot, filepath.FromSlash(entry.name))
		switch {
		case entry.isDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return fmt.Errorf("stage directory %q: %w", entry.name, err)
			}
		case entry.hasContent:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return fmt.Errorf("stage content directory %q: %w", entry.name, err)
			}
			perm := entry.mode.Perm()
			if perm == 0 {
				perm = 0644
			}
			if err := os.WriteFile(target, entry.data, perm); err != nil {
				return fmt.Errorf("stage content %q: %w", entry.name, err)
			}
		case entry.isSymlink:
			if err := stageSymlink(entry, target); err != nil {
				return err
			}
		default:
			if err := linkOrCopyFile(entry.path, target, entry.mode, entry.modTime); err != nil {
				return fmt.Errorf("stage file %q: %w", entry.name, err)
			}
		}
	}
	return nil
}

func stageSymlink(entry archiveEntry, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return fmt.Errorf("create symlink directory %q: %w", entry.name, err)
	}
	if err := os.Symlink(entry.linkTarget, target); err == nil {
		return nil
	}

	resolvedTarget := entry.linkTarget
	if !filepath.IsAbs(resolvedTarget) {
		resolvedTarget = filepath.Join(filepath.Dir(entry.path), resolvedTarget)
	}
	info, err := os.Stat(resolvedTarget)
	if err != nil {
		return fmt.Errorf("resolve symlink %q for external compressor: %w", entry.name, err)
	}
	if info.IsDir() {
		return fmt.Errorf("cannot stage symlink %q to directory for external compressor", entry.name)
	}
	return linkOrCopyFile(resolvedTarget, target, info.Mode(), info.ModTime())
}

func linkOrCopyFile(src, dst string, mode fs.FileMode, modTime time.Time) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}

	input, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source file: %w", err)
	}
	perm := mode.Perm()
	if perm == 0 {
		perm = 0644
	}
	output, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		_ = input.Close()
		return fmt.Errorf("create staged file: %w", err)
	}

	_, copyErr := io.Copy(output, input)
	closeOutErr := output.Close()
	closeInErr := input.Close()
	if copyErr != nil || closeOutErr != nil || closeInErr != nil {
		return errors.Join(copyErr, closeOutErr, closeInErr)
	}
	if !modTime.IsZero() {
		if err := os.Chtimes(dst, modTime, modTime); err != nil {
			return fmt.Errorf("preserve file time: %w", err)
		}
	}
	return nil
}

func pathWithin(child, parent string) bool {
	childAbs, err := filepath.Abs(child)
	if err != nil {
		return false
	}
	parentAbs, err := filepath.Abs(parent)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(parentAbs, childAbs)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}
