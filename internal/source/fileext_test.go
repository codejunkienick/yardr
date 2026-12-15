package source

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func makeZip(t *testing.T, entries [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ContainerExt identifies the six Office Open XML and OpenDocument zip
// containers from their archive structure alone and returns "" for any other
// zip or non-zip bytes.
func TestContainerExt(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name string
		data []byte
		want string
	}{
		{"docx", makeZip(t, [][2]string{{"[Content_Types].xml", "<Types/>"}, {"word/document.xml", "<doc/>"}}), ".docx"},
		{"xlsx", makeZip(t, [][2]string{{"[Content_Types].xml", "<Types/>"}, {"xl/workbook.xml", "<wb/>"}}), ".xlsx"},
		{"pptx", makeZip(t, [][2]string{{"[Content_Types].xml", "<Types/>"}, {"ppt/presentation.xml", "<p/>"}}), ".pptx"},
		{"odt", makeZip(t, [][2]string{{"mimetype", "application/vnd.oasis.opendocument.text"}, {"content.xml", "<doc/>"}}), ".odt"},
		{"ods", makeZip(t, [][2]string{{"mimetype", "application/vnd.oasis.opendocument.spreadsheet"}, {"content.xml", "<s/>"}}), ".ods"},
		{"odp", makeZip(t, [][2]string{{"mimetype", "application/vnd.oasis.opendocument.presentation"}, {"content.xml", "<p/>"}}), ".odp"},
		{"odt with trailing newline", makeZip(t, [][2]string{{"mimetype", "application/vnd.oasis.opendocument.text\n"}}), ".odt"},
		{"docx with content types after word", makeZip(t, [][2]string{{"word/document.xml", "<doc/>"}, {"[Content_Types].xml", "<Types/>"}}), ".docx"},
		{"ooxml first prefix wins", makeZip(t, [][2]string{{"[Content_Types].xml", "<Types/>"}, {"xl/workbook.xml", ""}, {"word/document.xml", ""}}), ".xlsx"},
		{"plain zip", makeZip(t, [][2]string{{"hello.txt", "hi"}}), ""},
		{"word entry without content types", makeZip(t, [][2]string{{"word/document.xml", "<doc/>"}}), ""},
		{"content types without office prefix", makeZip(t, [][2]string{{"[Content_Types].xml", "<Types/>"}, {"other/part.xml", ""}}), ""},
		{"unknown mimetype", makeZip(t, [][2]string{{"mimetype", "application/epub+zip"}}), ""},
		{"unknown mimetype does not fall through to ooxml", makeZip(t, [][2]string{{"mimetype", "application/epub+zip"}, {"[Content_Types].xml", ""}, {"word/document.xml", ""}}), ""},
		{"oversized mimetype", makeZip(t, [][2]string{{"mimetype", "application/vnd.oasis.opendocument.text" + strings.Repeat(" ", 100) + "extra"}}), ""},
		{"PK prefix not a zip", []byte("PK\x03\x04not a real zip archive"), ""},
		{"bare PK", []byte("PK"), ""},
		{"empty", nil, ""},
	}
	for _, r := range rows {
		if got := ContainerExt(r.data); got != r.want {
			t.Errorf("%s: ContainerExt = %q, want %q", r.name, got, r.want)
		}
	}
}
