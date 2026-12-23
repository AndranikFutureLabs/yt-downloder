package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"crypto/rand"
	"encoding/hex"
)

// ======================= Реестр задач =======================

type job struct {
	mu       sync.Mutex
	info     JobInfo
	logTail  []string
	cancel   context.CancelFunc
	startMod time.Time // время старта, чтобы найти свежий файл
}

var (
	jobsMu sync.Mutex
	jobs   = map[string]*job{}
	order  []string
)

func newJobID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (j *job) snapshot() JobInfo {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.info
}

func (j *job) set(status string) {
	j.mu.Lock()
	j.info.Status = status
	j.mu.Unlock()
}

func (j *job) fail(msg string) {
	j.mu.Lock()
	j.info.Status = "error"
	j.info.Error = msg
	j.mu.Unlock()
}

func (j *job) addLog(line string) {
	j.mu.Lock()
	j.logTail = append(j.logTail, line)
	if len(j.logTail) > 200 {
		j.logTail = j.logTail[len(j.logTail)-200:]
	}
	j.mu.Unlock()
}

func (j *job) setProgress(pct float64, speed, eta string) {
	j.mu.Lock()
	if pct > j.info.Progress && pct <= 100 {
		j.info.Progress = pct
	}
	j.info.Speed = speed
	j.info.ETA = eta
	j.mu.Unlock()
}

func (j *job) setTitle(t string) {
	j.mu.Lock()
	if t != "" {
		j.info.Title = t
	}
	j.mu.Unlock()
}

func (j *job) finish(file string) {
	j.mu.Lock()
	j.info.Status = "done"
	j.info.Progress = 100
	j.info.File = file
	j.mu.Unlock()
}

// ======================= Форматы (методика YTSage) =======================

// formatSelector возвращает -f строку. У мультиязычных HLS-форматов YouTube
// каждая языковая дорожка — отдельный формат с полем lang (96-0 = en-US,
// 96-2 = ru (original)), поэтому при указании языка предпочитай его с fallback.
func formatSelector(req DownloadRequest) string {
	lang := req.AudioLang // "ru", "en", "" = без предпочтения
	langF := ""
	if lang != "" {
		langF = "[lang^=" + lang + "]"
	}
	if req.Kind == "audio" {
		if langF != "" {
			return "ba" + langF + "/ba/b" + langF + "/b"
		}
		return "bestaudio[ext=m4a]/bestaudio/best"
	}
	var sel string
	switch req.Quality {
	case "best", "1080", "":
		if req.VideoOnly {
			sel = "96-0/bv/b" // прогрессивный 1080p, fallback на лучшее видео
		} else {
			sel = "96-0/bv*+ba/b" // прогрессивный HLS 1080p + fallback — рабочий путь из методики
		}
	case "2160", "1440", "720", "480", "360":
		h := req.Quality
		if req.VideoOnly {
			sel = fmt.Sprintf("bv*[height<=%s]/b[height<=%s]/b", h, h)
		} else {
			sel = fmt.Sprintf("bv*[height<=%s]+ba/b[height<=%s]/b", h, h)
		}
	default:
		sel = "96-0/bv*+ba/b"
	}
	if langF == "" {
		return sel
	}
	// Предпочесть форматы с нужным языком, при отсутствии — обычный выбор.
	pref := strings.ReplaceAll(sel, "96-0/", "b"+langF+"/96-0"+langF+"/")
	pref = strings.ReplaceAll(pref, "bv*", "bv*"+langF)
	pref = strings.ReplaceAll(pref, "+ba/", "+ba"+langF+"/")
	pref = strings.ReplaceAll(pref, "/b[height", "/b"+langF+"[height")
	return pref + "/" + sel
}

func buildArgs(req DownloadRequest, tmpOut string) []string {
	args := []string{}
	// Обход анти-бота: JS-рантайм deno (PO-токены) + клиент web_embedded.
	if fileExists(denoBin) {
		args = append(args, "--js-runtimes", "deno:"+denoBin)
	}
	args = append(args,
		"--extractor-args", "youtube:player_client=web_embedded,default",
		"-N", "4",
		"--continue",
		"--no-mtime",
		"--newline",
		"--no-playlist",
	)
	if p := req.Proxy.URL(); p != "" {
		args = append(args, "--proxy", p)
	}
	if fileExists(ffmpegBin) {
		args = append(args, "--ffmpeg-location", ffmpegBin)
	}

	if req.Kind == "audio" {
		args = append(args, "-f", formatSelector(req))
		if req.AudioFormat == "mp3" || req.AudioFormat == "m4a" {
			args = append(args, "-x", "--audio-format", req.AudioFormat, "--embed-thumbnail", "--add-metadata")
		} else {
			args = append(args, "--embed-metadata")
		}
		args = append(args, "-o", filepath.Join(tmpOut, "%(title)s [%(id)s].%(ext)s"))
	} else {
		args = append(args,
			"-f", formatSelector(req),
			"--merge-output-format", "mp4",
			"--embed-metadata",
			"-o", filepath.Join(tmpOut, "%(title)s_%(resolution)s_[%(id)s].%(ext)s"),
		)
	}
	args = append(args, req.URL)
	return args
}

// ======================= Запуск и разбор вывода =======================

var (
	reProgress = regexp.MustCompile(`\[download\]\s+([\d.]+)%.*?(?:at\s+([\w./]+(?:\s*[/~]\s*[\w./]+)?))?(?:\s+ETA\s+([\w:]+))?`)
	reTitle    = regexp.MustCompile(`\[download\] Destination: (.+)`)
)

// q — кавычки для cmd.exe.
func q(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

// newYtDlpCmd запускает yt-dlp через cmd.exe /s /c: прямой CreateProcess из Go
// ломает PyInstaller-загрузчик yt-dlp в части сред («Could not create temporary directory»),
// а через cmd — работает всегда.
func newYtDlpCmd(ctx context.Context, args []string) *exec.Cmd {
	cmdline := `cmd.exe /s /c "` + q(ytdlpBin) + " " + strings.Join(quoteArgs(args), " ") + `"`
	cmd := exec.CommandContext(ctx, "cmd.exe")
	hideWindow(cmd)
	cmd.SysProcAttr.CmdLine = cmdline
	// PyInstaller-загрузчик yt-dlp должен уметь писать во TEMP; системный %TEMP%
	// бывает недоступен «оторванным» процессам — направляем его в каталог приложения.
	if tmp := appTempDir(); tmp != "" {
		cmd.Env = append(os.Environ(), "TMP="+tmp, "TEMP="+tmp)
	}
	return cmd
}

// appTempDir — каталог .tmp рядом с исполняемым файлом сервера (доступен всегда,
// в отличие от системного %TEMP%); "" — если создать не удалось.
func appTempDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Join(filepath.Dir(exe), ".tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	return dir
}

func quoteArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		// `<`, `>`, `|`, `&`, `^`, `%`, `!`, `"` и пробелы — спецсимволы cmd.exe
		if strings.ContainsAny(a, ` <>"|&^%!`) {
			out[i] = q(a)
		} else {
			out[i] = a
		}
	}
	return out
}

func runYtDlp(ctx context.Context, j *job, args []string) error {
	cmd := newYtDlpCmd(ctx, args)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	go func() {
		sc2 := bufio.NewScanner(stderr)
		sc2.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc2.Scan() {
			if l := strings.TrimSpace(sc2.Text()); l != "" {
				j.addLog(l)
			}
		}
	}()
	j.addLog("CMD: "+cmd.SysProcAttr.CmdLine)
	log.Printf("запуск yt-dlp: %s", strings.Join(args, " "))
	if err := cmd.Start(); err != nil {
		return err
	}
	j.cancel = func() {
		// /T — убить и cmd.exe, и дочерний yt-dlp.
		kill := exec.Command("taskkill", "/F", "/T", "/PID", itoa(cmd.Process.Pid))
		hideWindow(kill)
		_ = kill.Run()
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		j.addLog(line)
		if m := reProgress.FindStringSubmatch(line); m != nil {
			pct := 0.0
			fmt.Sscanf(m[1], "%f", &pct)
			j.setProgress(pct, m[2], m[3])
		}
		if m := reTitle.FindStringSubmatch(line); m != nil && j.snapshot().Title == "" {
			name := filepath.Base(m[1])
			if i := strings.LastIndex(name, " ["); i > 0 {
				name = name[:i]
			}
			j.setTitle(name)
		}
		if strings.Contains(line, "ExtractAudio") {
			j.set("converting")
		} else if strings.Contains(line, "Merger") || strings.Contains(line, "Merging") {
			j.set("merging")
		}
	}
	return cmd.Wait()
}

// repairMp4 — ремонт контейнера через ffmpeg (прогрессивный 96 идёт как MPEG-TS в MP4).
func repairMp4(ctx context.Context, j *job, f string) (string, error) {
	if !fileExists(ffmpegBin) {
		return f, nil
	}
	fixed := strings.TrimSuffix(f, ".mp4") + "_fixed.mp4"
	cmd := exec.CommandContext(ctx, ffmpegBin, "-y", "-err_detect", "ignore_err",
		"-i", f, "-c", "copy", "-movflags", "+faststart", fixed)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	j.addLog("ffmpeg: " + strings.TrimSpace(tailLines(string(out), 3)))
	if err != nil {
		_ = os.Remove(fixed)
		return f, fmt.Errorf("ffmpeg repair: %v", err)
	}
	_ = os.Remove(f)
	return fixed, nil
}

// fixTemp — PyInstaller-загрузчик yt-dlp требует доступный %TEMP% и однозначное
// окружение; собираем дочерний env с нуля, без «унаследованного» мусора.
func fixTemp(cmd *exec.Cmd) {
	tmp := shortPath(filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp"))
	_ = os.MkdirAll(tmp, 0o755)
	env := []string{
		"SystemRoot=" + os.Getenv("SystemRoot"),
		"SystemDrive=" + os.Getenv("SystemDrive"),
		"windir=" + os.Getenv("windir"),
		"ComSpec=" + os.Getenv("ComSpec"),
		"PATH=" + os.Getenv("PATH"),
		"PATHEXT=" + os.Getenv("PATHEXT"),
		"LOCALAPPDATA=" + os.Getenv("LOCALAPPDATA"),
		"USERPROFILE=" + os.Getenv("USERPROFILE"),
		"HOMEDRIVE=" + os.Getenv("HOMEDRIVE"),
		"HOMEPATH=" + os.Getenv("HOMEPATH"),
		"APPDATA=" + os.Getenv("APPDATA"),
		"USERNAME=" + os.Getenv("USERNAME"),
		"TMP=" + tmp,
		"TEMP=" + tmp,
	}
	if h := os.Getenv("HTTPS_PROXY"); h != "" {
		env = append(env, "HTTPS_PROXY="+h, "https_proxy="+h)
	}
	if h := os.Getenv("HTTP_PROXY"); h != "" {
		env = append(env, "HTTP_PROXY="+h, "http_proxy="+h)
	}
	cmd.Env = env
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// newestFile — самый свежий завершённый файл (не .part) в каталоге, изменённый после t.
func newestFile(dir string, t time.Time) string {
	var best string
	var bestMod time.Time
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".part") || strings.HasSuffix(n, ".ytdl") || strings.HasSuffix(n, ".temp") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().Before(t.Add(-time.Second)) {
			continue
		}
		if info.ModTime().After(bestMod) {
			bestMod = info.ModTime()
			best = filepath.Join(dir, n)
		}
	}
	return best
}

// ======================= Обработчики API =======================

func handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req DownloadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json: " + err.Error()})
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	if !isYouTubeURL(req.URL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "не ссылка на YouTube"})
		return
	}
	if req.Kind != "video" && req.Kind != "audio" {
		req.Kind = "video"
	}
	if req.AudioLang == "any" {
		req.AudioLang = "" // любая дорожка, без предпочтения
	}
	if req.AudioLang == "" {
		req.AudioLang = "ru" // по умолчанию предпочитаем русскую дорожку (оригинал)
	}
	if req.Kind == "audio" && req.AudioFormat == "" {
		req.AudioFormat = "best"
	}

	ctx, cancel := context.WithCancel(context.Background())
	id := newJobID()
	j := &job{
		cancel: cancel,
		info: JobInfo{
			ID: id, URL: req.URL, Status: "extracting",
			CreatedAt: time.Now(),
		},
		startMod: time.Now().Add(-time.Second),
	}
	jobsMu.Lock()
	jobs[id] = j
	order = append(order, id)
	if len(order) > 50 { // храним историю modestно
		delete(jobs, order[0])
		order = order[1:]
	}
	jobsMu.Unlock()

	go func() {
		defer cancel()
		tmpOut := outDir // качаем сразу в финальный каталог
		err := runYtDlp(ctx, j, buildArgs(req, tmpOut))
		if ctx.Err() != nil {
			j.set("canceled")
			return
		}
		if err != nil {
			ee := strings.TrimSpace(err.Error())
			if exitErr, ok := err.(*exec.ExitError); ok {
				ee = fmt.Sprintf("yt-dlp завершился с кодом %d", exitErr.ExitCode())
			}
			// Подскажем типичную причину и приложим последнюю осмысленную строку лога
			hint := ""
			lastLine := ""
			for _, l := range j.logTail {
				if strings.Contains(l, "Sign in to confirm") {
					hint = " (анти-бот: обновите yt-dlp/deno — методика сломалась)"
				}
				if strings.HasPrefix(l, "ERROR") || strings.Contains(l, "не является") {
					lastLine = l
				}
			}
			if lastLine != "" {
				if len(lastLine) > 300 {
					lastLine = lastLine[:300]
				}
				ee += ": " + lastLine
			}
			j.fail(ee + hint)
			return
		}
		f := newestFile(outDir, j.startMod)
		if f == "" {
			j.fail("файл не найден после загрузки")
			return
		}
		// Ремонт MP4 (только видео; аудио не трогаем, mp3 уже конвертирован)
		if req.Kind == "video" && strings.HasSuffix(strings.ToLower(f), ".mp4") && !strings.Contains(strings.ToLower(f), "_fixed") {
			j.set("repairing")
			if fixed, rerr := repairMp4(ctx, j, f); rerr == nil {
				f = fixed
			} else {
				log.Printf("repair failed: %v (оставляю исходный файл)", rerr)
			}
		}
		j.finish(f)
		log.Printf("готово: %s", f)
	}()

	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func handleJob(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	jobsMu.Lock()
	j := jobs[id]
	jobsMu.Unlock()
	if j == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "задача не найдена"})
		return
	}
	j.mu.Lock()
	resp := map[string]any{
		"id": j.info.ID, "url": j.info.URL, "title": j.info.Title,
		"status": j.info.Status, "progress": j.info.Progress,
		"speed": j.info.Speed, "eta": j.info.ETA,
		"file": j.info.File, "error": j.info.Error,
		"log": strings.Join(j.logTail[max(0, len(j.logTail)-15):], "\n"),
	}
	j.mu.Unlock()
	writeJSON(w, http.StatusOK, resp)
}

func handleJobs(w http.ResponseWriter, r *http.Request) {
	jobsMu.Lock()
	list := make([]JobInfo, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		if j := jobs[order[i]]; j != nil {
			list = append(list, j.snapshot())
		}
	}
	jobsMu.Unlock()
	writeJSON(w, http.StatusOK, list)
}

func handleCancel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	jobsMu.Lock()
	j := jobs[body.ID]
	jobsMu.Unlock()
	if j == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "задача не найдена"})
		return
	}
	if j.cancel != nil {
		j.cancel()
	}
	writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
}

// handleInfo — как в YTSage: показывает название и доступные качества ролика.
func handleInfo(w http.ResponseWriter, r *http.Request) {
	url := strings.TrimSpace(r.URL.Query().Get("url"))
	if !isYouTubeURL(url) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "не ссылка на YouTube"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	args := []string{"-J", "--no-playlist"}
	if fileExists(denoBin) {
		args = append(args, "--js-runtimes", "deno:"+denoBin)
	}
	args = append(args, "--extractor-args", "youtube:player_client=web_embedded,default")
	if p := r.URL.Query().Get("proxy"); p != "" {
		args = append(args, "--proxy", p)
	}
	args = append(args, url)
	cmd := newYtDlpCmd(ctx, args)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		detail := err.Error()
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			detail = string(ee.Stderr)
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "yt-dlp: " + tailLines(detail, 4)})
		return
	}
	var meta struct {
		Title   string `json:"title"`
		Dur     any    `json:"duration"`
		Formats []struct {
			Height   int    `json:"height"`
			Vcodec   string `json:"vcodec"`
			Acodec   string `json:"acodec"`
			Lang     string `json:"language"`
		} `json:"formats"`
	}
	if err := json.Unmarshal(out, &meta); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "json: " + err.Error()})
		return
	}
	seen := map[int]bool{}
	heights := []int{}
	langsSeen := map[string]bool{}
	langs := []string{}
	for _, f := range meta.Formats {
		if f.Height >= 144 && f.Vcodec != "none" && !seen[f.Height] {
			seen[f.Height] = true
			heights = append(heights, f.Height)
		}
		if l := strings.TrimSpace(f.Lang); l != "" && !langsSeen[l] {
			langsSeen[l] = true
			langs = append(langs, l)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(heights)))
	writeJSON(w, http.StatusOK, map[string]any{"title": meta.Title, "heights": heights, "langs": langs})
}

func isYouTubeURL(u string) bool {
	u = strings.ToLower(u)
	for _, host := range []string{"youtube.com/", "youtu.be/", "m.youtube.com/", "music.youtube.com/", "youtube-nocookie.com/"} {
		if strings.Contains(u, "://"+host) || strings.Contains(u, "://www."+host) {
			return true
		}
	}
	return false
}

var _ = errors.New
