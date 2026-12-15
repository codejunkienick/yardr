package source

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
)

// maxMimetypeBytes bounds the read of an OpenDocument container's mimetype
// entry so a crafted zip cannot expand unboundedly when inspected for a name.
const maxMimetypeBytes = 100

// ContainerExt returns the file extension of an Office Open XML or
// OpenDocument zip container read from data, or "" when data is no zip or
// holds another kind of archive. Only entry names and the single small
// mimetype entry are read; nothing is extracted.
func ContainerExt(data []byte) string {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ""
	}
	var hasContentTypes bool
	var ooxml string
	for _, f := range r.File {
		if f.Name == "mimetype" {
			return odfExt(f)
		}
		if f.Name == "[Content_Types].xml" {
			hasContentTypes = true
			continue
		}
		if ooxml == "" {
			switch {
			case strings.HasPrefix(f.Name, "word/"):
				ooxml = ".docx"
			case strings.HasPrefix(f.Name, "xl/"):
				ooxml = ".xlsx"
			case strings.HasPrefix(f.Name, "ppt/"):
				ooxml = ".pptx"
			}
		}
	}
	if hasContentTypes {
		return ooxml
	}
	return ""
}

// odfExt maps an OpenDocument container's mimetype entry to its extension,
// reading at most maxMimetypeBytes so a crafted entry cannot decompress more.
func odfExt(f *zip.File) string {
	rc, err := f.Open()
	if err != nil {
		return ""
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxMimetypeBytes))
	if err != nil || len(b) == maxMimetypeBytes {
		return ""
	}
	switch strings.TrimSpace(string(b)) {
	case "application/vnd.oasis.opendocument.text":
		return ".odt"
	case "application/vnd.oasis.opendocument.spreadsheet":
		return ".ods"
	case "application/vnd.oasis.opendocument.presentation":
		return ".odp"
	}
	return ""
}
