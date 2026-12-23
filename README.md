# yt-downloader — сервер загрузок YouTube (Go) + кнопка в расширении

> ⚠️ **Внимание:** проект выполняет запросы к YouTube — сервису, закрытому РКН на территории РФ. Без прокси-соединения загрузка работать не будет: расширение направляет весь трафик YouTube через прокси, и тот же прокси используется сервером для скачивания. Используйте в соответствии с законодательством вашей страны.

![Кнопка «Скачать» на YouTube](docs/screenshot.png)

> **Установка одной программой:** запустите `installer\yt-downloader-setup.exe` — он установит сервер (с иконкой, автозапуском и ярлыками), скопирует расширение и откроет инструкцию по его подключению в Chrome (3 клика: chrome://extensions → режим разработчика → «Загрузить распакованное» → папка `%LOCALAPPDATA%\yt-downloader\extension`).
> Тихая установка: `yt-downloader-setup.exe /VERYSILENT`.

Реализация методики из «Скачивание с YouTube — рабочий метод» (связка yt-dlp + deno + клиент `web_embedded` + прогрессивные форматы + ремонт MP4 через ffmpeg) в виде локального HTTP-сервера на Go, управляемого кнопкой «Скачать» из расширения YouTube Proxy Router.

## Сборка из исходников

```powershell
cd C:\AI\yt-downloder
$env:GOCACHE="$PWD\.gocache"; go build -ldflags "-s -w" -o yt-downloader.exe .   # иконка уже вшита через rsrc (.syso)
& "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe" installer\yt-downloader.iss # установщик
```


## Как это работает

```
Браузер (кнопка «Скачать» на YouTube / в popup расширения)
   │  chrome.runtime.sendMessage (DL_*)
   ▼
background.js расширения  ──HTTP──►  Go-сервер  127.0.0.1:8765
   (подставляет текущий прокси      │  yt-dlp.exe + deno.exe   ← обход анти-бота
    из настроек расширения)         │  ffmpeg.exe              ← склейка/ремонт/mp3
                                    ▼
                            C:\AI\yt-downloder\downloads (или outdir.txt)
```

Прокси расширение передаёт то же самое, что использует для YouTube (хост/порт/логин/пароль из настроек расширения), поэтому загрузка идёт через тот же канал, что и просмотр.

## Запуск сервера

```powershell
C:\AI\yt-downloder\yt-downloader.exe
```

Слушает `http://127.0.0.1:8765` (флаг `-listen` для смены). Пути к yt-dlp/deno/ffmpeg берутся стандартные (YTSage bin, ffmpeg 9.1), переопределяются переменными окружения `YTDL_BIN`, `DENO_BIN`, `FFMPEG_BIN`.

**Каталог загрузок**: по умолчанию `%USERPROFILE%\Downloads`. Файл `outdir.txt` рядом с exe (первая строка — путь) переопределяет его. Сейчас там указан `C:\AI\yt-downloder\downloads` — удалите файл, чтобы качать в «Загрузки».

## API

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/api/health` | проверка доступности и наличия yt-dlp/deno/ffmpeg |
| GET | `/api/info?url=…` | название, доступные высоты и языки аудиодорожек (`langs`) |
| POST | `/api/download` | запуск загрузки: `{url, kind: "video"\|"audio", videoOnly, quality: "best"\|"2160"…\|"360", audioFormat: "best"\|"mp3"\|"m4a", audioLang: "ru"\|"en"\|"any", proxy:{host,port,user,pass}}` → `{id}` |
| GET | `/api/job?id=…` | статус: progress %, скорость, ETA, файл, последние строки лога |
| POST | `/api/cancel` | `{id}` — отмена (taskkill /T) |

## Расширение (C:\AI\yt-proxy-extension)

После обновления манифеста (content script, permission `tabs`) расширение нужно **перезагрузить** на странице `chrome://extensions`.

- Кнопка **«⬇ Скачать»** появляется на страницах просмотра YouTube (под видео, рядом с «Поделиться»). Открывает панель: видео+звук / только видео / только звук, выбор качества (список из `/api/info`), формат звука mp3/m4a, прогресс, отмена.
- В popup расширения — тот же блок скачивания для активной вкладки с YouTube.
- Если сервер не запущен, панель показывает подсказку. Запросы идут через service worker, прокси подставляется автоматически.

## Форматы (по методике)

- 1080p/best — прогрессивный `96-0` (HLS) с fallback `bv*+ba/b`, затем ремонт контейнера `ffmpeg -err_detect ignore_err -c copy -movflags +faststart` → `*_fixed.mp4`.
- Прочие высоты — `bv*[height<=N]+ba/b[height<=N]` (или `bv*[height<=N]` в режиме «только видео»).
- Аудио — `bestaudio[ext=m4a]/bestaudio`; mp3/m4a — конвертация + обложка + теги (`-x --embed-thumbnail --add-metadata`).
- Всегда: `--js-runtimes deno:…`, `--extractor-args youtube:player_client=web_embedded,default`, `-N 4 --continue --no-mtime`.

## Поддержание работоспособности

То же, что в методике: периодически обновлять `yt-dlp.exe` (`yt-dlp -U`) и deno (через YTSage). Если появился «Sign in to confirm you're not a bot» — методика устарела, обновить движки.

---

© 2024-2026 AndranikFutureLabs. Все права защищены.
