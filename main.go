// yt-downloader — локальный сервер загрузок YouTube (по методике YTSage:
// yt-dlp + deno + web_embedded + прогрессивные форматы), управляется из браузерного расширения.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// exeDir — каталог исполняемого файла сервера.
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func envOr(env, def string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	return def
}

var (
	listen = flag.String("listen", "127.0.0.1:8765", "listen address")
)

// toolPath — путь к инструменту: сначала собственная папка приложения (bin\),
// затем переменная окружения, затем старые системные расположения (YTSage/ffmpeg).
func toolPath(name, envVar, legacy string) string {
	local := filepath.Join(exeDir(), "bin", name)
	if fileExists(local) {
		return local
	}
	if v := os.Getenv(envVar); v != "" && fileExists(v) {
		return v
	}
	if fileExists(legacy) {
		return legacy
	}
	return local // отсутствует — health покажет false
}

var (
	ytdlpBin  = toolPath("yt-dlp.exe", "YTDL_BIN", filepath.Join(os.Getenv("LOCALAPPDATA"), "YTSage", "bin", "yt-dlp.exe"))
	denoBin   = toolPath("deno.exe", "DENO_BIN", filepath.Join(os.Getenv("LOCALAPPDATA"), "YTSage", "bin", "deno.exe"))
	ffmpegBin = toolPath("ffmpeg.exe", "FFMPEG_BIN", `C:\Users\Администратор\AppData\Local\ffmpeg\ffmpeg-9.1-essentials_build\bin\ffmpeg.exe`)
	outDir    = envOr("YTDL_OUT_DIR", filepath.Join(os.Getenv("USERPROFILE"), "Downloads"))
)

type ProxyCfg struct {
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	Pass string `json:"pass,omitempty"`
}

func (p ProxyCfg) URL() string {
	if p.Host == "" || p.Port == 0 {
		return "" // yt-dlp возьмёт HTTP_PROXY/HTTPS_PROXY из окружения
	}
	auth := ""
	if p.User != "" {
		auth = p.User
		if p.Pass != "" {
			auth += ":" + p.Pass
		}
		auth += "@"
	}
	return "http://" + auth + p.Host + ":" + itoa(p.Port)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

type DownloadRequest struct {
	URL         string   `json:"url"`
	Kind        string   `json:"kind"`        // "video" | "audio"
	VideoOnly   bool     `json:"videoOnly"`   // видео без звуковой дорожки
	Quality     string   `json:"quality"`     // "best","2160","1440","1080","720","480","360"
	AudioFormat string   `json:"audioFormat"` // "best" | "mp3" | "m4a"
	AudioLang   string   `json:"audioLang"`   // предпочитаемый язык дорожки: "ru", "en", "" = любой
	Proxy       ProxyCfg `json:"proxy"`
}

type JobInfo struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	Status    string    `json:"status"` // extracting, downloading, merging, repairing, converting, done, error, canceled
	Progress  float64   `json:"progress"`
	Speed     string    `json:"speed,omitempty"`
	ETA       string    `json:"eta,omitempty"`
	File      string    `json:"file,omitempty"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

func main() {
	flag.Parse()
	// Конфиг-файл рядом с exe: outdir.txt — каталог для загрузок (по одной строке пути).
	if b, err := os.ReadFile(filepath.Join(exeDir(), "outdir.txt")); err == nil {
		if d := strings.TrimSpace(string(b)); d != "" {
			outDir = d
		}
	}
	_ = os.MkdirAll(outDir, 0o755)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", cors(handleHealth))
	mux.HandleFunc("/api/info", cors(handleInfo))
	mux.HandleFunc("/api/download", cors(handleDownload))
	mux.HandleFunc("/api/job", cors(handleJob))
	mux.HandleFunc("/api/jobs", cors(handleJobs))
	mux.HandleFunc("/api/cancel", cors(handleCancel))

	log.Printf("Выход:   %s", outDir)
	log.Printf("yt-dlp:  %s", ytdlpBin)
	log.Printf("deno:    %s", denoBin)
	log.Printf("ffmpeg:  %s", ffmpegBin)
	log.Printf("Слушаю  http://%s", *listen)
	if err := http.ListenAndServe(*listen, mux); err != nil {
		log.Fatal(err)
	}
}

func cors(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"ytdlp":  fileExists(ytdlpBin),
		"deno":   fileExists(denoBin),
		"ffmpeg": fileExists(ffmpegBin),
		"ytdlpPath":  ytdlpBin,
		"denoPath":   denoBin,
		"ffmpegPath": ffmpegBin,
		"outDir": outDir,
		"proxy":  envOr("HTTPS_PROXY", envOr("HTTP_PROXY", "")),
		"tmpRaw": filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp"),
		"tmpShort": func() string {
			return shortPath(filepath.Join(os.Getenv("LOCALAPPDATA"), "Temp"))
		}(),
		"nenv": len(os.Environ()),
	})
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
