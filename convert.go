package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

//go:embed engine.py
var helper string

type converter struct{ audiveris, python, pdfinfo string }

func newConverter() (converter, error) {
	var c converter
	var err error
	for name, dst := range map[string]*string{
		setting("AUDIVERIS_BIN", "Audiveris"): &c.audiveris,
		setting("PYTHON_BIN", "python3"):      &c.python,
		"pdfinfo":                             &c.pdfinfo,
	} {
		*dst, err = exec.LookPath(name)
		if err != nil {
			return c, err
		}
	}
	return c, nil
}

// Keep a bounded diagnostic tail even for long scores.
type tailBuffer []byte

func (b *tailBuffer) Write(p []byte) (int, error) {
	const capBytes = 32 << 10
	n := len(p)
	if n >= capBytes {
		*b = append((*b)[:0], p[n-capBytes:]...)
		return n, nil
	}
	if extra := len(*b) + n - capBytes; extra > 0 {
		*b = append((*b)[:0], (*b)[extra:]...)
	}
	*b = append(*b, p...)
	return n, nil
}

func runTool(ctx context.Context, work, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "LC_ALL=C", "XDG_CACHE_HOME="+filepath.Join(work, "cache"),
		"XDG_CONFIG_HOME="+filepath.Join(work, "config"), "XDG_DATA_HOME="+filepath.Join(work, "data"))
	var out tailBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil && ctx.Err() == nil {
		log.Printf("%s (%s): %v\n%s", filepath.Base(bin), filepath.Base(filepath.Dir(work)), err, strings.TrimSpace(string(out)))
	}
	return string(out), err
}

var (
	pdfPages  = regexp.MustCompile(`(?m)^Pages:\s+([0-9]+)\s*$`)
	pdfSize   = regexp.MustCompile(`(?m)^Page\s+\d+ size:\s+([0-9.]+) x ([0-9.]+) pts`)
	pdfLocked = regexp.MustCompile(`(?m)^Encrypted:\s+yes\b`)
)

func (c converter) checkPDF(ctx context.Context, work, input string) error {
	info, err := runTool(ctx, work, c.pdfinfo, "-f", "1", "-l", "20", "-box", input)
	if err != nil || pdfLocked.MatchString(info) {
		return errors.New("PDF повреждён или защищён паролем.")
	}
	match := pdfPages.FindStringSubmatch(info)
	if match == nil {
		return errors.New("Не удалось прочитать страницы PDF.")
	}
	n, err := strconv.Atoi(match[1])
	if err != nil || n < 1 || n > 20 {
		return errors.New("Допускается от 1 до 20 страниц PDF.")
	}
	sizes := pdfSize.FindAllStringSubmatch(info, -1)
	if len(sizes) != n {
		return errors.New("Не удалось определить размеры страниц PDF.")
	}
	for _, size := range sizes {
		width, _ := strconv.ParseFloat(size[1], 64)
		height, _ := strconv.ParseFloat(size[2], 64)
		// Convert PDF points to pixels at the recognizer's 300 dpi.
		w, h := width*300/72, height*300/72
		if w <= 0 || h <= 0 || w*h > 48e6 || w > 32767 || h > 32767 {
			return errors.New("Страница PDF слишком велика для распознавания.")
		}
	}
	return nil
}

var scoreName = regexp.MustCompile(`^input(?:\.mvt([0-9]+))?\.xml$`)

func scoreExports(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type movement struct {
		path  string
		index int
	}
	var scores []movement
	for _, entry := range entries {
		m := scoreName.FindStringSubmatch(entry.Name())
		if m == nil || !entry.Type().IsRegular() {
			continue
		}
		index, _ := strconv.Atoi(m[1])
		scores = append(scores, movement{filepath.Join(dir, entry.Name()), index})
	}
	sort.Slice(scores, func(i, j int) bool { return scores[i].index < scores[j].index })
	var paths []string
	for _, score := range scores {
		paths = append(paths, score.path)
	}
	return paths, nil
}

func hasNotation(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(data))
	isScore, hasPitch := false, false
	depth := 0
	for {
		token, err := d.Token()
		if err != nil {
			return err == io.EOF && depth == 0 && isScore && hasPitch
		}
		switch node := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				if isScore || node.Name.Local != "score-partwise" {
					return false
				}
				isScore = true
			}
			depth++
			if node.Name.Local == "pitch" || node.Name.Local == "unpitched" {
				hasPitch = true
			}
		case xml.EndElement:
			depth--
		}
	}
}

// Audiveris records the absolute input path in both MusicXML source fields.
var sourceField = regexp.MustCompile(`(<source>|<miscellaneous-field name="source-file">)[^<]*`)

func (c converter) convert(ctx context.Context, dir, statusURL string) ([]artifact, string, error) {
	work := filepath.Join(dir, "work")
	result := filepath.Join(dir, "result")
	for _, path := range []string{work, result} {
		if err := os.RemoveAll(path); err != nil {
			return nil, "", err
		}
		if err := os.Mkdir(path, 0700); err != nil {
			return nil, "", err
		}
	}
	inputs, err := filepath.Glob(filepath.Join(dir, "input.*"))
	if err != nil || len(inputs) != 1 {
		return nil, "", errors.New("Исходный файл недоступен.")
	}
	input := inputs[0]
	var warnings []string
	if filepath.Ext(input) == ".pdf" {
		if err := c.checkPDF(ctx, work, input); err != nil {
			return nil, "", err
		}
	} else {
		normalized := filepath.Join(work, "input.png")
		info, err := runTool(ctx, work, c.python, "-c", helper, "photo", input, normalized)
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() == 3 {
				return nil, "", errors.New("Изображение слишком велико. Максимум 48 Мп и 32 767 пикселей по стороне.")
			}
			return nil, "", errors.New("Не удалось прочитать изображение. Сохраните его как JPEG или PNG.")
		}
		if strings.TrimSpace(info) == "small-staff" {
			warnings = append(warnings, "На исходном снимке мелкие ноты. Сверьте высоты, повторы и подписи аккордов с оригиналом.")
		}
		input = normalized
	}
	output := filepath.Join(work, "export")
	omrLog, omrErr := runTool(ctx, work, c.audiveris, "-batch", "-transcribe", "-export",
		"-constant", "org.audiveris.omr.sheet.BookManager.useCompression=false",
		"-constant", "org.audiveris.omr.sheet.BookManager.useOpus=false",
		"-constant", "org.audiveris.omr.text.Language.defaultSpecification="+setting("OCR_LANGUAGES", "eng"),
		"-output", output, "--", input)
	paths, err := scoreExports(output)
	if err != nil || len(paths) == 0 {
		return nil, "", errors.New("Не удалось распознать ноты. Попробуйте более чёткий и ровный снимок печатной страницы.")
	}
	var files []artifact
	if strings.Contains(omrLog, "no correct rhythm") {
		warnings = append(warnings, "Распознаватель обнаружил такты с несогласованным ритмом. Проверьте длительности нот и пауз перед воспроизведением.")
	}
	if omrErr != nil {
		warnings = append(warnings, "Часть материала могла быть пропущена при распознавании.")
	}
	for i, path := range paths {
		base := "score"
		if len(paths) > 1 {
			base = fmt.Sprintf("score-%02d", i+1)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, "", err
		}
		if !hasNotation(data) {
			warnings = append(warnings, fmt.Sprintf("В части %d не удалось прочитать ноты.", i+1))
			continue
		}
		name := base + ".musicxml"
		musicXML := filepath.Join(result, name)
		data = sourceField.ReplaceAll(data, []byte("${1}"+filepath.Base(inputs[0])))
		if err := os.WriteFile(musicXML, data, 0600); err != nil {
			return nil, "", err
		}
		files = append(files, artifact{"musicxml", name, statusURL + "/files/" + name})
		midiName := base + ".mid"
		midi := filepath.Join(result, midiName)
		_, err = runTool(ctx, work, c.python, "-c", helper, "midi", musicXML, midi)
		if err != nil || !isMIDI(midi) {
			os.Remove(midi)
			warnings = append(warnings, "Не удалось создать "+midiName+". Партитуру можно прослушать в нотном редакторе.")
			continue
		}
		files = append(files, artifact{"midi", midiName, statusURL + "/files/" + midiName})
	}
	if len(files) == 0 {
		return nil, "", errors.New("В партитуре не удалось распознать ни одной ноты.")
	}
	return files, strings.Join(warnings, " "), nil
}

func isMIDI(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [18]byte
	_, err = io.ReadFull(f, hdr[:])
	return err == nil && bytes.Equal(hdr[:4], []byte("MThd")) && bytes.Equal(hdr[14:], []byte("MTrk"))
}
