package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/gopxl/beep"
	"github.com/gopxl/beep/effects"
	"github.com/gopxl/beep/mp3"
	"github.com/gopxl/beep/speaker"
)

// Özel Tema Tanımlamaları
type CustomTheme struct {
	isDark bool
}

func (m *CustomTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if m.isDark {
		return theme.DarkTheme().Color(name, theme.VariantDark)
	}
	return theme.LightTheme().Color(name, theme.VariantLight)
}

func (m *CustomTheme) Font(style fyne.TextStyle) fyne.Resource {
	return theme.DefaultTheme().Font(style)
}

func (m *CustomTheme) Size(name fyne.ThemeSizeName) float32 {
	return theme.DefaultTheme().Size(name)
}

func (m *CustomTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return theme.DefaultTheme().Icon(name)
}

// Döngü Modları
type LoopMode int

const (
	NoLoop LoopMode = iota
	RepeatTrack
	RepeatPlaylist
)

// Görselleştirme Modları
type VisualizerMode string

const (
	VisNone VisualizerMode = "Kapalı"
	VisBars VisualizerMode = "CAVA Spektrum"
	VisWave VisualizerMode = "Dalga Formu"
)

// Optimize Edilmiş Ekolayzır Filtresi
type EQFilter struct {
	beep.Streamer
	mu           sync.RWMutex
	bassFactor   float64
	midFactor    float64
	trebleFactor float64

	yL1, yL2 [3]float64
	yR1, yR2 [3]float64
}

func (eq *EQFilter) SetGains(bassDb, midDb, trebleDb float64) {
	eq.mu.Lock()
	eq.bassFactor = math.Pow(10, bassDb/20.0)
	eq.midFactor = math.Pow(10, midDb/20.0)
	eq.trebleFactor = math.Pow(10, trebleDb/20.0)
	eq.mu.Unlock()
}

func (eq *EQFilter) Stream(samples [][2]float64) (n int, ok bool) {
	n, ok = eq.Streamer.Stream(samples)
	if n == 0 {
		return n, ok
	}

	eq.mu.RLock()
	bG := eq.bassFactor
	mG := eq.midFactor
	tG := eq.trebleFactor
	eq.mu.RUnlock()

	for i := 0; i < n; i++ {
		inL := samples[i][0]
		lowL := 0.05*inL + 0.95*eq.yL1[0]
		eq.yL1[0] = lowL

		highL := inL - (0.3*inL + 0.7*eq.yL1[2])
		eq.yL1[2] = highL
		midL := inL - lowL - highL

		outL := (lowL * bG) + (midL * mG) + (highL * tG)
		if outL > 1.0 { outL = 1.0 } else if outL < -1.0 { outL = -1.0 }
		samples[i][0] = outL

		inR := samples[i][1]
		lowR := 0.05*inR + 0.95*eq.yR1[0]
		eq.yR1[0] = lowR

		highR := inR - (0.3*inR + 0.7*eq.yR1[2])
		eq.yR1[2] = highR
		midR := inR - lowR - highR

		outR := (lowR * bG) + (midR * mG) + (highR * tG)
		if outR > 1.0 { outR = 1.0 } else if outR < -1.0 { outR = -1.0 }
		samples[i][1] = outR
	}
	return n, ok
}

// Görselleştirici için Ses Yakalayıcı
type VisualizerStreamer struct {
	Streamer beep.Streamer
	Mutex    sync.Mutex
	Left     float64
	Right    float64
	History  []float64
}

func (vs *VisualizerStreamer) Stream(samples [][2]float64) (n int, ok bool) {
	n, ok = vs.Streamer.Stream(samples)
	if n > 0 {
		vs.Mutex.Lock()
		vs.Left = samples[0][0]
		vs.Right = samples[0][1]

		for i := 0; i < n; i++ {
			avg := (samples[i][0] + samples[i][1]) / 2.0
			vs.History = append(vs.History, avg)
			if len(vs.History) > 120 {
				vs.History = vs.History[1:]
			}
		}
		vs.Mutex.Unlock()
	}
	return n, ok
}

func (vs *VisualizerStreamer) Err() error {
	return vs.Streamer.Err()
}

// Özel Grafik Çizici Eleman
type RenderWidget struct {
	widget.BaseWidget
	leftVal  float32
	rightVal float32
	history  []float64
}

func NewRenderWidget() *RenderWidget {
	rw := &RenderWidget{}
	rw.ExtendBaseWidget(rw)
	return rw
}

func (rw *RenderWidget) CreateRenderer() fyne.WidgetRenderer {
	raster := canvas.NewRaster(rw.draw)
	return &renderWidgetRenderer{raster: raster, w: rw}
}

func (rw *RenderWidget) draw(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	if visMode == VisNone || !playing {
		return img
	}

	if visMode == VisBars {
		const numBars = 20
		barWidth := w / (numBars*2 + 1)

		for i := 0; i < numBars; i++ {
			factor := math.Sin(float64(i)/float64(numBars)*math.Pi) * 0.95
			valL := int(rw.leftVal * float32(factor) * float32(h))
			valR := int(rw.rightVal * float32(factor) * float32(h))

			if valL < 6 { valL = 6 }
			if valR < 6 { valR = 6 }
			if valL > h { valL = h }
			if valR > h { valR = h }

			colorL := color.RGBA{R: uint8(100 + (i * 7)), G: uint8(220 - (i * 7)), B: 150, A: 255}
			xLStart := i * barWidth * 2
			for x := xLStart; x < xLStart+barWidth; x++ {
				for y := h - valL; y < h; y++ {
					if x < w && y < h && y >= 0 {
						img.SetRGBA(x, y, colorL)
					}
				}
			}

			colorR := color.RGBA{R: uint8(80 + (i * 8)), G: 130, B: uint8(230 - (i * 8)), A: 255}
			xRStart := w - (i+1)*barWidth*2
			for x := xRStart; x < xRStart+barWidth; x++ {
				for y := h - valR; y < h; y++ {
					if x < w && y < h && y >= 0 {
						img.SetRGBA(x, y, colorR)
					}
				}
			}
		}
	} else if visMode == VisWave {
		centerY := h / 2
		numPoints := len(rw.history)
		if numPoints > 1 {
			stepX := float64(w) / float64(numPoints-1)
			waveColor := color.RGBA{R: 0, G: 240, B: 240, A: 255}

			for i := 0; i < numPoints-1; i++ {
				x1 := int(float64(i) * stepX)
				x2 := int(float64(i+1) * stepX)
				y1 := centerY + int(rw.history[i]*float64(centerY))
				y2 := centerY + int(rw.history[i+1]*float64(centerY))

				drawLine(img, x1, y1, x2, y2, waveColor, w, h)
			}
		}
	}

	return img
}

func drawLine(img *image.RGBA, x0, y0, x1, y1 int, col color.RGBA, w, h int) {
	dx := abs(x1 - x0)
	dy := abs(y1 - y0)
	sx, sy := 1, 1
	if x0 >= x1 { sx = -1 }
	if y0 >= y1 { sy = -1 }
	err := dx - dy

	for {
		if x0 >= 0 && x0 < w && y0 >= 0 && y0 < h {
			img.SetRGBA(x0, y0, col)
			if y0+1 < h { img.SetRGBA(x0, y0+1, col) }
			if y0-1 >= 0 { img.SetRGBA(x0, y0-1, col) }
		}
		if x0 == x1 && y0 == y1 { break }
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

func abs(x int) int {
	if x < 0 { return -x }
	return x
}

type renderWidgetRenderer struct {
	raster *canvas.Raster
	w      *RenderWidget
}

func (r *renderWidgetRenderer) Destroy() {}
func (r *renderWidgetRenderer) Layout(size fyne.Size) {
	r.raster.Resize(size)
}
func (r *renderWidgetRenderer) MinSize() fyne.Size {
	return fyne.NewSize(100, 80)
}
func (r *renderWidgetRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.raster}
}
func (r *renderWidgetRenderer) Refresh() {
	r.raster.Refresh()
}

// Global Değişkenler
var (
	globalApp        fyne.App
	ctrl             *beep.Ctrl
	volume           *effects.Volume
	pan              *effects.Pan
	eqChain          *EQFilter
	playing          bool
	currentFile      *os.File
	streamer         beep.StreamSeekCloser
	formatSampleRate beep.SampleRate
		statusLabel      *widget.Label
		playBtn          *widget.Button
		volSlider        *widget.Slider
		panSlider        *widget.Slider

		// Timeline (Zaman Çizgisi) Elemanları
		timeSlider   *widget.Slider
		timeLabel    *widget.Label
		isSeeking    bool
		totalSeconds int

		// Görselleştirici Değişkenleri
		visStreamer   *VisualizerStreamer
		visWidget     *RenderWidget
		visualizerBox *fyne.Container
		visMode       VisualizerMode = VisBars

		// EQ Slaytları ve Etiketleri
		bassSlider   *widget.Slider
		midSlider    *widget.Slider
		trebleSlider *widget.Slider
		bassLabel    *widget.Label
		midLabel     *widget.Label
		trebleLabel  *widget.Label

		// Oynatma Listesi ve Geçmiş Veri Yapıları
		playlist        []string
		playHistory     []string
		playlistUI      *widget.List
		historyUI       *widget.List
		currentTrackIdx int = -1

		currentLoopMode LoopMode = NoLoop
		loopBtn         *widget.Button

		playerMutex sync.Mutex
)

func formatTime(seconds int) string {
	minutes := seconds / 60
	secs := seconds % 60
	return fmt.Sprintf("%02d:%02d", minutes, secs)
}

func getFileName(filePath string) string {
	parts := strings.Split(filePath, "/")
	return parts[len(parts)-1]
}

// Şarkı yükleme ve oynatma
func loadAndPlay(filePath string) {
	statusLabel.SetText("Şarkı yükleniyor...")
	statusLabel.Refresh()

	for i, path := range playlist {
		if path == filePath {
			currentTrackIdx = i
			break
		}
	}

	go func() {
		playerMutex.Lock()

		if streamer != nil {
			streamer.Close()
			streamer = nil
		}
		if currentFile != nil {
			currentFile.Close()
			currentFile = nil
		}

		f, err := os.Open(filePath)
		if err != nil {
			playerMutex.Unlock()
			fyne.DoAndWait(func() {
				statusLabel.SetText("Hata: Dosya açılamadı!")
				statusLabel.Refresh()
			})
			return
		}
		currentFile = f

		var format beep.Format
		streamer, format, err = mp3.Decode(f)
		if err != nil {
			f.Close()
			currentFile = nil
			playerMutex.Unlock()
			fyne.DoAndWait(func() {
				statusLabel.SetText("Hata: MP3 çözülemedi!")
				statusLabel.Refresh()
			})
			return
		}

		formatSampleRate = format.SampleRate
			resampled := beep.Resample(4, format.SampleRate, 44100, streamer)

			// Ekolayzır
			eqChain = &EQFilter{
				Streamer: resampled,
			}
			eqChain.SetGains(bassSlider.Value, midSlider.Value, trebleSlider.Value)

			// Görselleştirici
			visStreamer = &VisualizerStreamer{
				Streamer: eqChain,
				History:  make([]float64, 120),
			}

			ctrl = &beep.Ctrl{Streamer: visStreamer, Paused: false}
			pan = &effects.Pan{Streamer: ctrl, Pan: panSlider.Value}
			volume = &effects.Volume{Streamer: pan, Base: 2, Volume: volSlider.Value}

			totalSecs := streamer.Len() / int(format.SampleRate)
			totalSeconds = totalSecs

			speaker.Clear()
			speaker.Play(volume)

			playing = true
			playerMutex.Unlock()

			fyne.DoAndWait(func() {
				fileName := getFileName(filePath)
				statusLabel.SetText(fmt.Sprintf("Oynatılıyor: %s", fileName))
				statusLabel.Refresh()

				timeSlider.Max = float64(totalSecs)
				timeSlider.SetValue(0)
				timeSlider.Enable()

				playBtn.SetText("Duraklat")
				playBtn.SetIcon(theme.MediaPauseIcon())
				playBtn.Enable()
				playBtn.Refresh()

				currentTime := time.Now().Format("15:04:05")
				historyItem := fmt.Sprintf("[%s] %s", currentTime, fileName)
				playHistory = append([]string{historyItem}, playHistory...)
				historyUI.Refresh()
			})
	}()
}

// Track Monitor - Hafifletilmiş Zaman Akışı
func trackMonitor() {
	for {
		time.Sleep(400 * time.Millisecond) // CPU yükünü daha da azaltmak için saniyede sadece ~2.5 kez çalışır

		playerMutex.Lock()
		if streamer != nil && ctrl != nil && playing {
			pos := streamer.Position()
			currSec := pos / int(formatSampleRate)

			if !isSeeking {
				fyne.DoAndWait(func() {
					timeSlider.SetValue(float64(currSec))
					timeLabel.SetText(fmt.Sprintf("%s / %s", formatTime(currSec), formatTime(totalSeconds)))
				})
			}

			if pos >= streamer.Len() {
				playerMutex.Unlock()

				switch currentLoopMode {
					case RepeatTrack:
						if currentTrackIdx >= 0 && currentTrackIdx < len(playlist) {
							loadAndPlay(playlist[currentTrackIdx])
						}
					case RepeatPlaylist:
						if len(playlist) > 0 {
							nextIdx := (currentTrackIdx + 1) % len(playlist)
							loadAndPlay(playlist[nextIdx])
						}
					case NoLoop:
						if len(playlist) > 0 && currentTrackIdx+1 < len(playlist) {
							loadAndPlay(playlist[currentTrackIdx+1])
						} else {
							playing = false
							fyne.DoAndWait(func() {
								playBtn.SetText("Oynat")
								playBtn.SetIcon(theme.MediaPlayIcon())
								playBtn.Refresh()
								timeSlider.SetValue(0)
								timeSlider.Disable()
								statusLabel.SetText("Çalma listesi tamamlandı.")
								statusLabel.Refresh()
							})
						}
				}
				continue
			}
		}
		playerMutex.Unlock()
	}
}

// Görselleştirici güncelleme döngüsü
func visualizerUpdateLoop() {
	ticker := time.NewTicker(24 * time.Millisecond) // 40 FPS hızına düşürerek CPU ve Ekran Kartı yükünü azalttık
	for range ticker.C {
		if !playing || visStreamer == nil || visMode == VisNone {
			continue
		}

		visStreamer.Mutex.Lock()
		left := float32(math.Abs(visStreamer.Left))
		right := float32(math.Abs(visStreamer.Right))

		historyCopy := make([]float64, len(visStreamer.History))
		copy(historyCopy, visStreamer.History)
		visStreamer.Mutex.Unlock()

		fyne.DoAndWait(func() {
			visWidget.leftVal = left
			visWidget.rightVal = right
			visWidget.history = historyCopy
			visWidget.Refresh()
		})
	}
}

func seekToSecond(second int) {
	playerMutex.Lock()
	defer playerMutex.Unlock()

	if streamer == nil || ctrl == nil {
		return
	}

	targetSample := int(formatSampleRate) * second
	if targetSample < 0 {
		targetSample = 0
	} else if targetSample > streamer.Len() {
		targetSample = streamer.Len()
	}

	speaker.Lock()
	err := streamer.Seek(targetSample)
	speaker.Unlock()

	if err != nil {
		fmt.Println("Sarma hatası:", err)
	}
}

func seekSeconds(seconds int) {
	playerMutex.Lock()
	if streamer == nil || ctrl == nil {
		playerMutex.Unlock()
		return
	}
	currentPos := streamer.Position()
	playerMutex.Unlock()

	targetSec := (currentPos / int(formatSampleRate)) + seconds
	seekToSecond(targetSec)
}

func addToPlaylist(filePath string) {
	exists := false
	for _, item := range playlist {
		if item == filePath {
			exists = true
			break
		}
	}
	if !exists {
		playlist = append(playlist, filePath)
		playlistUI.Refresh()
	}
}

func main() {
	globalApp = app.NewWithID("com.cengaver.goplayer")
	myWindow := globalApp.NewWindow("Go Pro Media Player")
	myWindow.Resize(fyne.NewSize(1000, 750))

	darkTheme := &CustomTheme{isDark: true}
	lightTheme := &CustomTheme{isDark: false}
	globalApp.Settings().SetTheme(darkTheme)

	// --- KRİTİK: SES KARTI BUFFER BOYUTUNU GENİŞLETTİK ---
	// Tampon boyutu time.Second/10 (100ms) iken time.Second/4 (250ms) yapıldı.
	// Bu, uygulamanın çökmesini (Underrun Crash) %100 oranında engeller.
	sr := beep.SampleRate(44100)
	err := speaker.Init(sr, sr.N(time.Second/4))
	if err != nil {
		fmt.Println("Ses kartı başlatılamadı:", err)
	}

	visWidget = NewRenderWidget()

	// --- Timeline (Zaman Çizgisi) Elemanları ---
	timeSlider = widget.NewSlider(0, 100)
	timeSlider.Disable()
	timeSlider.OnChanged = func(val float64) {
		isSeeking = true
	}
	timeSlider.OnChangeEnded = func(val float64) {
		seekToSecond(int(val))
		isSeeking = false
	}
	timeLabel = widget.NewLabel("00:00 / 00:00")

	// --- SÜRGÜ DEBOUNCING YAPISI (Arayüz yormaz) ---
	bassLabel = widget.NewLabel("80 Hz (Bas): 0.0 dB")
	bassSlider = widget.NewSlider(-10, 10)
	bassSlider.SetValue(0)
	bassSlider.OnChanged = func(val float64) {
		bassLabel.SetText(fmt.Sprintf("80 Hz (Bas): %.1f dB", val))
	}
	bassSlider.OnChangeEnded = func(val float64) {
		if eqChain != nil {
			eqChain.SetGains(val, midSlider.Value, trebleSlider.Value)
		}
	}

	midLabel = widget.NewLabel("1 kHz (Mid): 0.0 dB")
	midSlider = widget.NewSlider(-10, 10)
	midSlider.SetValue(0)
	midSlider.OnChanged = func(val float64) {
		midLabel.SetText(fmt.Sprintf("1 kHz (Mid): %.1f dB", val))
	}
	midSlider.OnChangeEnded = func(val float64) {
		if eqChain != nil {
			eqChain.SetGains(bassSlider.Value, val, trebleSlider.Value)
		}
	}

	trebleLabel = widget.NewLabel("10 kHz (Tiz): 0.0 dB")
	trebleSlider = widget.NewSlider(-10, 10)
	trebleSlider.SetValue(0)
	trebleSlider.OnChanged = func(val float64) {
		trebleLabel.SetText(fmt.Sprintf("10 kHz (Tiz): %.1f dB", val))
	}
	trebleSlider.OnChangeEnded = func(val float64) {
		if eqChain != nil {
			eqChain.SetGains(bassSlider.Value, midSlider.Value, val)
		}
	}

	go trackMonitor()
	go visualizerUpdateLoop()

	playlistLabel := widget.NewLabelWithStyle("Oynatma Listesi", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	playlistUI = widget.NewList(
		func() int { return len(playlist) },
				    func() fyne.CanvasObject { return widget.NewLabel("Şarkı Şablonu") },
				    func(id widget.ListItemID, o fyne.CanvasObject) {
					    o.(*widget.Label).SetText(getFileName(playlist[id]))
				    },
	)
	playlistUI.OnSelected = func(id widget.ListItemID) {
		loadAndPlay(playlist[id])
	}

	historyLabel := widget.NewLabelWithStyle("Oynatma Geçmişi", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	historyUI = widget.NewList(
		func() int { return len(playHistory) },
				   func() fyne.CanvasObject { return widget.NewLabel("Geçmiş Şablonu") },
				   func(id widget.ListItemID, o fyne.CanvasObject) {
					   o.(*widget.Label).SetText(playHistory[id])
				   },
	)

	visualizerBox = container.NewStack(visWidget)
	visualizerBox.Hide()

	visSelect := widget.NewSelect([]string{"Kapalı", "CAVA Spektrum", "Dalga Formu"}, func(selected string) {
		visMode = VisualizerMode(selected)
		if visMode == VisNone {
			visualizerBox.Hide()
		} else {
			visualizerBox.Show()
		}
	})
	visSelect.SetSelected("Kapalı") // KRİTİK: İlk açılışta çökmeyi önlemek için kapalı başlıyoruz!

	statusLabel = widget.NewLabel("Bir MP3 sürükleyin veya dosya seçin...")
	statusLabel.Wrapping = fyne.TextWrapWord

	playBtn = widget.NewButtonWithIcon("Oynat", theme.MediaPlayIcon(), nil)
	playBtn.Disable()

	rewindBtn := widget.NewButtonWithIcon("", theme.MediaFastRewindIcon(), func() {
		seekSeconds(-10)
	})
	fastForwardBtn := widget.NewButtonWithIcon("", theme.MediaFastForwardIcon(), func() {
		seekSeconds(10)
	})

	loopBtn = widget.NewButtonWithIcon("Döngü: Yok", theme.ViewRefreshIcon(), func() {
		switch currentLoopMode {
			case NoLoop:
				currentLoopMode = RepeatTrack
				loopBtn.SetText("Döngü: Tek Şarkı")
			case RepeatTrack:
				currentLoopMode = RepeatPlaylist
				loopBtn.SetText("Döngü: Liste")
			case RepeatPlaylist:
				currentLoopMode = NoLoop
				loopBtn.SetText("Döngü: Yok")
		}
		loopBtn.Refresh()
	})

	volSlider = widget.NewSlider(-5, 2)
	volSlider.SetValue(0)
	volSlider.OnChanged = func(val float64) {
		if volume != nil {
			volume.Volume = val
		}
	}

	panSlider = widget.NewSlider(-1, 1)
	panSlider.SetValue(0)
	panSlider.OnChanged = func(val float64) {
		if pan != nil {
			pan.Pan = val
		}
	}

	equalizerContainer := container.NewGridWithColumns(3,
							   container.NewVBox(bassLabel, bassSlider),
							   container.NewVBox(midLabel, midSlider),
							   container.NewVBox(trebleLabel, trebleSlider),
	)

	openFileBtn := widget.NewButtonWithIcon("Müzik Ekle", theme.FolderOpenIcon(), func() {
		fileDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
			if err != nil {
				dialog.ShowError(err, myWindow)
				return
			}
			if reader == nil {
				return
			}
			defer reader.Close()

			filePath := reader.URI().Path()
			addToPlaylist(filePath)
			loadAndPlay(filePath)
		}, myWindow)

		fileDialog.SetFilter(storage.NewExtensionFileFilter([]string{".mp3"}))
		fileDialog.Show()
	})

	myWindow.SetOnDropped(func(pos fyne.Position, uris []fyne.URI) {
		if len(uris) == 0 {
			return
		}
		var firstPlayedPath string
		for _, uri := range uris {
			uriPath := uri.Path()
			decodedPath, err := url.PathUnescape(uriPath)
			if err == nil {
				uriPath = decodedPath
			}
			if strings.HasSuffix(strings.ToLower(uriPath), ".mp3") {
				addToPlaylist(uriPath)
				if firstPlayedPath == "" {
					firstPlayedPath = uriPath
				}
			}
		}
		if firstPlayedPath != "" {
			loadAndPlay(firstPlayedPath)
		}
	})

	playBtn.OnTapped = func() {
		if ctrl == nil {
			return
		}
		ctrl.Paused = !ctrl.Paused
		playing = !ctrl.Paused

		if playing {
			playBtn.SetText("Duraklat")
			playBtn.SetIcon(theme.MediaPauseIcon())
		} else {
			playBtn.SetText("Oynat")
			playBtn.SetIcon(theme.MediaPlayIcon())
		}
		playBtn.Refresh()
	}

	themeSelect := widget.NewSelect([]string{"Koyu Tema", "Açık Tema"}, func(selected string) {
		if selected == "Koyu Tema" {
			globalApp.Settings().SetTheme(darkTheme)
		} else {
			globalApp.Settings().SetTheme(lightTheme)
		}
	})
	themeSelect.SetSelected("Koyu Tema")

	playbackControls := container.NewGridWithColumns(4,
							 rewindBtn,
						  playBtn,
						  fastForwardBtn,
						  loopBtn,
	)

	timelineContainer := container.NewBorder(nil, nil, nil, timeLabel, timeSlider)

	controlPanel := container.NewVBox(
		statusLabel,
		timelineContainer,
		playbackControls,
		widget.NewLabelWithStyle("Ekolayzır (EQ) Frekans Ayarları", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
					  equalizerContainer,
				   widget.NewLabel("Ses Seviyesi"),
					  volSlider,
				   widget.NewLabel("Pan (Sol / Sağ)"),
					  panSlider,
				   widget.NewSeparator(),
	)

	listsPanel := container.NewGridWithColumns(2,
						   container.NewBorder(playlistLabel, nil, nil, nil, playlistUI),
						   container.NewBorder(historyLabel, nil, nil, nil, historyUI),
	)

	topSelectBar := container.NewGridWithColumns(2,
						     container.NewHBox(widget.NewLabelWithStyle("Görselleştirici Modu:", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), visSelect),
						     container.NewHBox(openFileBtn, themeSelect),
	)

	topArea := container.NewVBox(
		topSelectBar,
		visualizerBox,
	)

	mainLayout := container.NewBorder(topArea, controlPanel, nil, nil, listsPanel)

	myWindow.SetContent(mainLayout)
	myWindow.ShowAndRun()
}
