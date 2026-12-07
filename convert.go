package main

import (
	"bufio"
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
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
)

//go:embed engine.py
var helper string

type converter struct{ audiveris, python, pdfinfo string }

func newConverter() (converter, error) {
	var c converter
	programs := map[string]*string{
		setting("AUDIVERIS_BIN", "Audiveris"): &c.audiveris, "pdfinfo": &c.pdfinfo,
	}
	switch setting("OUTPUT_FORMAT", "full") {
	case "full":
		programs[setting("PYTHON_BIN", "python3")] = &c.python
	case "musicxml":
	default:
		return c, errors.New("OUTPUT_FORMAT должен быть full или musicxml")
	}
	for name, dst := range programs {
		bin, err := exec.LookPath(name)
		if err != nil {
			return c, err
		}
		*dst = bin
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

func (c converter) convert(ctx context.Context, dir, statusURL string, xmlOnly bool) ([]artifact, string, error) {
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
	page := photoInput{path: input}
	if filepath.Ext(input) == ".pdf" {
		if err := c.checkPDF(ctx, work, input); err != nil {
			return nil, "", err
		}
	} else {
		page, err = preparePhoto(ctx, input, work)
		if err != nil {
			return nil, "", err
		}
		debug.FreeOSMemory()
		if page.smallStaff {
			warnings = append(warnings, "На исходном снимке мелкий нотный стан. Сверьте высоту нот и знаки альтерации с оригиналом.")
		}
	}
	output := filepath.Join(work, "export")
	paths, omrLog, omrErr := c.transcribe(ctx, work, output, page)
	if len(paths) == 0 && page.grayscale != "" && ctx.Err() == nil {
		if err := os.Rename(page.grayscale, page.path); err != nil {
			return nil, "", err
		}
		output = filepath.Join(work, "retry")
		paths, omrLog, omrErr = c.transcribe(ctx, work, output, page)
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if len(paths) == 0 {
		return nil, "", errors.New("Не удалось распознать ноты. Попробуйте более чёткий и ровный снимок печатной страницы.")
	}
	var files []artifact
	logs, _ := filepath.Glob(filepath.Join(output, "*.log"))
	if bars := uncertainBars(logs); len(bars) > 0 {
		warnings = append(warnings, "Проверьте длительности нот и пауз. Такты с несогласованным ритмом — "+strings.Join(bars, ", ")+".")
	} else if strings.Contains(omrLog, "no correct rhythm") {
		warnings = append(warnings, "Распознаватель обнаружил такты с несогласованным ритмом. Проверьте длительности нот и пауз.")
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
		if xmlOnly || c.python == "" {
			continue
		}
		midiName := base + ".mid"
		midi := filepath.Join(result, midiName)
		_, err = runTool(ctx, work, c.python, "-c", helper, musicXML, midi)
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

func (c converter) transcribe(ctx context.Context, work, output string, page photoInput) ([]string, string, error) {
	args := []string{"-batch", "-swap", "-transcribe", "-export",
		"-constant", "org.audiveris.omr.sheet.BookManager.useCompression=false",
		"-constant", "org.audiveris.omr.sheet.BookManager.useOpus=false",
		"-constant", "org.audiveris.omr.text.Language.defaultSpecification=" + setting("OCR_LANGUAGES", "eng")}
	if page.smallStaff {
		// A dot next to a sustained note can also be close to another voice's rest.
		args = append(args, "-constant", "org.audiveris.omr.sig.relation.AugmentationRelation.restHeightRatio=0.25")
	}
	logText, err := runTool(ctx, work, c.audiveris, append(args, "-output", output, "--", page.path)...)
	paths, readErr := scoreExports(output)
	if err == nil {
		err = readErr
	}
	return paths, logText, err
}

var badRhythm = regexp.MustCompile(`MeasureStack#([0-9]+) no correct rhythm`)

func uncertainBars(logs []string) []string {
	var bars []string
	seen := map[string]bool{}
	for _, path := range logs {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			m := badRhythm.FindStringSubmatch(scanner.Text())
			if m != nil && !seen[m[1]] {
				if len(bars) == 12 {
					f.Close()
					return append(bars, "…")
				}
				seen[m[1]] = true
				bars = append(bars, m[1])
			}
		}
		f.Close()
	}
	return bars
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
