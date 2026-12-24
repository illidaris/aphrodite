package convert

import (
	"archive/tar"
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func writeZIPArchive(archivePath string, entries []archiveEntry) (retErr error) {
	file, err := os.OpenFile(archivePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create zip archive: %w", err)
	}
	zipWriter := zip.NewWriter(file)
	defer func() {
		if err := zipWriter.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("close zip archive: %w", err)
		}
		if err := file.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("close zip file: %w", err)
		}
	}()

	for _, entry := range entries {
		if err := writeZIPEntry(zipWriter, entry); err != nil {
			return err
		}
	}
	return nil
}

func writeZIPEntry(zipWriter *zip.Writer, entry archiveEntry) error {
	header := &zip.FileHeader{
		Name:     entry.name,
		Method:   zip.Deflate,
		Modified: entry.modTime,
	}
	if entry.isDir {
		header.Name = strings.TrimSuffix(entry.name, "/") + "/"
		header.Method = zip.Store
	} else if entry.isSymlink {
		header.Method = zip.Store
	}
	header.SetMode(entry.mode)

	writer, err := zipWriter.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("create zip entry %q: %w", entry.name, err)
	}
	if entry.isDir {
		return nil
	}
	if entry.isSymlink {
		if _, err := io.WriteString(writer, entry.linkTarget); err != nil {
			return fmt.Errorf("write zip symlink %q: %w", entry.name, err)
		}
		return nil
	}
	if err := copyEntryContent(writer, entry); err != nil {
		return fmt.Errorf("write zip entry %q: %w", entry.name, err)
	}
	return nil
}

func writeTARArchive(archivePath string, entries []archiveEntry) (retErr error) {
	file, err := os.OpenFile(archivePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("create tar archive: %w", err)
	}
	tarWriter := tar.NewWriter(file)
	defer func() {
		if err := tarWriter.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("close tar archive: %w", err)
		}
		if err := file.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("close tar file: %w", err)
		}
	}()

	for _, entry := range entries {
		header, err := buildTARHeader(entry)
		if err != nil {
			return err
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			return fmt.Errorf("write tar header %q: %w", entry.name, err)
		}
		if header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA {
			if err := copyEntryContent(tarWriter, entry); err != nil {
				return fmt.Errorf("write tar entry %q: %w", entry.name, err)
			}
		}
	}
	return nil
}

func buildTARHeader(entry archiveEntry) (*tar.Header, error) {
	var (
		header *tar.Header
		err    error
	)
	if entry.hasContent {
		header = &tar.Header{
			Name:     entry.name,
			Mode:     int64(entry.mode.Perm()),
			Size:     int64(len(entry.data)),
			ModTime:  entry.modTime,
			Typeflag: tar.TypeReg,
		}
	} else {
		header, err = tar.FileInfoHeader(entry.info, entry.linkTarget)
		if err != nil {
			return nil, fmt.Errorf("build tar header %q: %w", entry.name, err)
		}
		header.Name = entry.name
		if entry.isDir && !strings.HasSuffix(header.Name, "/") {
			header.Name += "/"
		}
		if entry.isSymlink {
			header.Typeflag = tar.TypeSymlink
			header.Linkname = entry.linkTarget
			header.Size = 0
		}
	}
	return header, nil
}

func copyEntryContent(writer io.Writer, entry archiveEntry) error {
	if entry.hasContent {
		if _, err := writer.Write(entry.data); err != nil {
			return err
		}
		return nil
	}

	file, err := os.Open(entry.path)
	if err != nil {
		return fmt.Errorf("open source file: %w", err)
	}
	written, copyErr := io.Copy(writer, file)
	closeErr := file.Close()
	if copyErr != nil {
		return errors.Join(fmt.Errorf("copy source file: %w", copyErr), closeErr)
	}
	if entry.size >= 0 && written != entry.size {
		return errors.Join(fmt.Errorf("source file %q changed while compressing: wrote %d of %d bytes", entry.path, written, entry.size), closeErr)
	}
	return closeErr
}
