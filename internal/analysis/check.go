package analysis

import (
	"archive/zip"
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path"
	"strings"
	"unicode/utf8"

	"vyshbuild/internal/api"
)

const maxZipEntries = 2000
const maxExpandedSize = 64 << 20

func evaluate(data []byte, filename string) (string, []api.Check) {
	if len(data) == 0 {
		return "unknown", []api.Check{{Name: "nonempty", Passed: false, Detail: "Файл пуст"}}
	}
	ext := strings.ToLower(path.Ext(filename))
	if ext == ".zip" {
		return evaluateZip(data)
	}
	switch ext {
	case ".go", ".kt", ".java", ".py", ".c", ".cpp", ".cc", ".cxx":
		valid := utf8.Valid(data) && len(bytes.TrimSpace(data)) > 0 && !bytes.ContainsRune(data, 0)
		detail := "Файл содержит непустой текст UTF-8"
		if !valid {
			detail = "Требуется непустой текстовый файл UTF-8"
		}
		checks := []api.Check{{Name: "source_text", Passed: valid, Detail: detail}}
		if ext == ".go" && valid {
			checks = append(checks, api.Check{
				Name: "go_entry_point", Passed: goMain(filename, data), Detail: "Ожидается package main с функцией main без параметров",
			})
		}
		return ext[1:], checks
	default:
		return "unknown", []api.Check{{Name: "format", Passed: false, Detail: "Загрузите ZIP или исходник Go, Kotlin, Java, Python, C либо C++"}}
	}
}

func evaluateZip(data []byte) (string, []api.Check) {
	files, err := inspectZip(data)
	if err != nil {
		return "zip", []api.Check{{Name: "zip_integrity", Passed: false, Detail: err.Error()}}
	}
	checks := []api.Check{{Name: "zip_integrity", Passed: true, Detail: fmt.Sprintf("Прочитано файлов: %d", len(files))}}
	for _, rule := range []struct {
		kind       string
		marker     string
		extensions []string
		entryPoint bool
	}{
		{"go", "go.mod", []string{".go"}, true},
		{"gradle", "build.gradle.kts", []string{".kt", ".java"}, false},
		{"gradle", "build.gradle", []string{".kt", ".java"}, false},
		{"maven", "pom.xml", []string{".java"}, false},
		{"cmake", "CMakeLists.txt", []string{".c", ".cpp", ".cc", ".cxx"}, false},
		{"make", "Makefile", []string{".c", ".cpp", ".cc", ".cxx"}, false},
	} {
		haveMarker := false
		for marker := range files {
			if path.Base(marker) != rule.marker {
				continue
			}
			haveMarker = true
			dir := path.Dir(marker)
			for name, isMain := range files {
				if !underDir(name, dir) || strings.HasSuffix(name, "_test.go") || (rule.entryPoint && !isMain) {
					continue
				}
				for _, ext := range rule.extensions {
					if strings.EqualFold(path.Ext(name), ext) {
						return rule.kind, append(checks, api.Check{
							Name: "project_structure", Passed: true, Detail: rule.marker + " и подходящие исходники найдены",
						})
					}
				}
			}
		}
		if haveMarker {
			detail := rule.marker + " найден, но рядом нет ожидаемых исходников"
			if rule.entryPoint {
				detail = "go.mod найден, но рядом нет исходника с package main и функцией main"
			}
			return rule.kind, append(checks, api.Check{Name: "project_structure", Passed: false, Detail: detail})
		}
	}
	for name := range files {
		if strings.EqualFold(path.Ext(name), ".py") {
			return "python", append(checks, api.Check{Name: "project_structure", Passed: true, Detail: "Найден непустой файл .py"})
		}
	}
	return "unknown", append(checks, api.Check{Name: "project_structure", Passed: false, Detail: "Не найдены признаки поддерживаемого проекта"})
}

func inspectZip(data []byte) (map[string]bool, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть ZIP")
	}
	if len(archive.File) > maxZipEntries {
		return nil, fmt.Errorf("в архиве более %d записей", maxZipEntries)
	}
	left := int64(maxExpandedSize)
	files := make(map[string]bool)
	for _, f := range archive.File {
		name := f.Name
		clean := path.Clean(name)
		if strings.ContainsAny(name, "\\:\x00") || path.IsAbs(name) || clean == ".." ||
			strings.HasPrefix(clean, "../") || clean != strings.TrimSuffix(name, "/") {
			return nil, fmt.Errorf("архив содержит недопустимый путь")
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() {
			return nil, fmt.Errorf("архив содержит ссылку или специальный файл")
		}
		if f.UncompressedSize64 > uint64(left) {
			return nil, fmt.Errorf("содержимое ZIP превышает 64 МиБ")
		}
		if _, exists := files[clean]; exists {
			return nil, fmt.Errorf("архив содержит повторяющиеся пути")
		}
		r, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("не удалось прочитать запись ZIP")
		}
		var n int64
		var isMain bool
		limited := io.LimitReader(r, left+1)
		if strings.EqualFold(path.Ext(clean), ".go") && f.UncompressedSize64 <= 1<<20 {
			var source []byte
			source, err = io.ReadAll(io.LimitReader(limited, (1<<20)+1))
			n = int64(len(source))
			isMain = n <= 1<<20 && goMain(clean, source)
			if err == nil && n > 1<<20 {
				err = fmt.Errorf("исходник Go превысил заявленный размер")
			}
		} else {
			n, err = io.Copy(io.Discard, limited)
		}
		r.Close()
		if err != nil || n > left || uint64(n) != f.UncompressedSize64 {
			return nil, fmt.Errorf("ZIP повреждён или превышает ограничение размера")
		}
		left -= n
		if n > 0 {
			files[clean] = isMain
		}
	}
	return files, nil
}

func underDir(name, dir string) bool {
	return dir == "." || strings.HasPrefix(name, dir+"/")
}

func goMain(name string, data []byte) bool {
	src, err := parser.ParseFile(token.NewFileSet(), name, data, parser.SkipObjectResolution)
	if err != nil || src.Name.Name != "main" {
		return false
	}
	for _, decl := range src.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == "main" && fn.Recv == nil && fn.Body != nil &&
			fn.Type.TypeParams.NumFields() == 0 && fn.Type.Params.NumFields() == 0 && fn.Type.Results.NumFields() == 0 {
			return true
		}
	}
	return false
}
