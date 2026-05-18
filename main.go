package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/gopxl/beep"
	"github.com/gopxl/beep/effects"
	"github.com/gopxl/beep/mp3"
	"github.com/gopxl/beep/speaker"
	"github.com/ncruces/zenity" // YEREL DIALOG KÜTÜPHANESİ
)

// Equalizer yapısı 5 bant ekolayzır için
type Equalizer struct {
	Bass    float64 // 60 Hz
	LowMid  float64 // 250 Hz
	Mid     float64 // 1 kHz
	HighMid float64 // 4 kHz
	Treble  float64 // 16 kHz
}

// Player yapısı tüm durumu kontrol eder
type Player struct {
	window       fyne.Window
	ctrl         *beep.Ctrl
	volume       *effects.Volume
	streamer     beep.StreamSeekCloser
	playing      bool
	mu           sync.Mutex
	statusLabel  *widget.Label
	playBtn      *widget.Button
	playlist     []string
	playlistUI   *widget.List
	equalizer    *Equalizer
	volumeSlider *widget.Slider
}

// loadMedia hem yerel dosyaları hem de URL'leri açar
func (p *Player) loadMedia(path string) {
	p.mu.Lock()
	if p.streamer != nil {
		p.streamer.Close()
	}
	p.mu.Unlock()

	var reader io.ReadCloser
	var err error

	// URL kontrolü
	if strings.HasPrefix(path, "http") {
		p.statusLabel.SetText("Medya indiriliyor, lütfen bekleyin...")
		resp, err := http.Get(path)
		if err != nil {
			p.statusLabel.SetText("Bağlantı Hatası: " + err.Error())
			return
		}
		defer resp.Body.Close()

		data, err := io.ReadAll(resp.Body)
		if err != nil {
			p.statusLabel.SetText("Yükleme Hatası: " + err.Error())
			return
		}
		reader = io.NopCloser(bytes.NewReader(data))
	} else {
		// Yerel dosya kontrolü
		reader, err = os.Open(path)
		if err != nil {
			p.statusLabel.SetText("Dosya Hatası: " + err.Error())
			return
		}
	}

	s, format, err := mp3.Decode(reader)
	if err != nil {
		p.statusLabel.SetText("MP3 Formatı Geçersiz")
		reader.Close()
		return
	}

	p.mu.Lock()
	p.streamer = s

	var resampled beep.Streamer = s
	if format.SampleRate != 44100 {
		resampled = beep.Resample(2, format.SampleRate, 44100, s)
	}

	p.ctrl = &beep.Ctrl{Streamer: resampled, Paused: false}
	p.volume = &effects.Volume{Streamer: p.ctrl, Base: 2, Volume: p.volumeSlider.Value - 1}

	speaker.Clear()
	speaker.Play(p.volume)
	p.playing = true
	p.mu.Unlock()

	p.statusLabel.SetText("Oynatılıyor: " + getFileName(path))
	p.playBtn.SetIcon(theme.MediaPauseIcon())
	p.playBtn.Enable()
}

func getFileName(path string) string {
	if u, err := url.Parse(path); err == nil && u.Scheme != "" {
		parts := strings.Split(u.Path, "/")
		return parts[len(parts)-1]
	}
	parts := strings.Split(path, string(os.PathSeparator))
	return parts[len(parts)-1]
}

// createEqualizerUI ekolayzır arayüzünü oluşturur
func (p *Player) createEqualizerUI() fyne.CanvasObject {
	p.equalizer = &Equalizer{
		Bass:    0,
		LowMid:  0,
		Mid:     0,
		HighMid: 0,
		Treble:  0,
	}

	bassSlider := widget.NewSlider(-12, 12)
	bassSlider.Step = 0.1
	bassLabel := widget.NewLabel("Bass (60 Hz): 0")
	bassSlider.OnChanged = func(f float64) {
		p.mu.Lock()
		p.equalizer.Bass = f
		p.mu.Unlock()
		bassLabel.SetText(fmt.Sprintf("Bass (60 Hz): %.1f", f))
	}

	lowMidSlider := widget.NewSlider(-12, 12)
	lowMidSlider.Step = 0.1
	lowMidLabel := widget.NewLabel("Alçak Orta (250 Hz): 0")
	lowMidSlider.OnChanged = func(f float64) {
		p.mu.Lock()
		p.equalizer.LowMid = f
		p.mu.Unlock()
		lowMidLabel.SetText(fmt.Sprintf("Alçak Orta (250 Hz): %.1f", f))
	}

	midSlider := widget.NewSlider(-12, 12)
	midSlider.Step = 0.1
	midLabel := widget.NewLabel("Orta (1 kHz): 0")
	midSlider.OnChanged = func(f float64) {
		p.mu.Lock()
		p.equalizer.Mid = f
		p.mu.Unlock()
		midLabel.SetText(fmt.Sprintf("Orta (1 kHz): %.1f", f))
	}

	highMidSlider := widget.NewSlider(-12, 12)
	highMidSlider.Step = 0.1
	highMidLabel := widget.NewLabel("Yüksek Orta (4 kHz): 0")
	highMidSlider.OnChanged = func(f float64) {
		p.mu.Lock()
		p.equalizer.HighMid = f
		p.mu.Unlock()
		highMidLabel.SetText(fmt.Sprintf("Yüksek Orta (4 kHz): %.1f", f))
	}

	trebleSlider := widget.NewSlider(-12, 12)
	trebleSlider.Step = 0.1
	trebleLabel := widget.NewLabel("Tiz (16 kHz): 0")
	trebleSlider.OnChanged = func(f float64) {
		p.mu.Lock()
		p.equalizer.Treble = f
		p.mu.Unlock()
		trebleLabel.SetText(fmt.Sprintf("Tiz (16 kHz): %.1f", f))
	}

	return widget.NewCard("EKOLAYZİR", "", container.NewVBox(
		bassLabel, bassSlider,
		lowMidLabel, lowMidSlider,
		midLabel, midSlider,
		highMidLabel, highMidSlider,
		trebleLabel, trebleSlider,
	))
}

// createVolumeUI ses seviyesi kontrolü için UI oluşturur
func (p *Player) createVolumeUI() fyne.CanvasObject {
	p.volumeSlider = widget.NewSlider(0, 2)
	p.volumeSlider.Step = 0.05
	p.volumeSlider.Value = 1
	volumeLabel := widget.NewLabel("Ses: 1.00")
	p.volumeSlider.OnChanged = func(f float64) {
		p.mu.Lock()
		if p.volume != nil {
			p.volume.Volume = f - 1
		}
		p.mu.Unlock()
		volumeLabel.SetText(fmt.Sprintf("Ses: %.2f", f))
	}

	return container.NewVBox(
		volumeLabel,
		p.volumeSlider,
	)
}

func main() {
	myApp := app.NewWithID("com.mustafa.goplayer")
	myWindow := myApp.NewWindow("Go Pro Player")
	myWindow.Resize(fyne.NewSize(1000, 700))

	sr := beep.SampleRate(44100)
	err := speaker.Init(sr, sr.N(time.Second/10))
	if err != nil {
		fmt.Printf("Ses kartı başlatılamadı: %v\n", err)
	}

	p := &Player{window: myWindow}
	p.statusLabel = widget.NewLabel("Bir müzik kaynağı seçin...")

	volumeUI := p.createVolumeUI()

	p.playBtn = widget.NewButtonWithIcon("Oynat", theme.MediaPlayIcon(), func() {
		if p.ctrl != nil {
			p.mu.Lock()
			p.ctrl.Paused = !p.ctrl.Paused
			p.playing = !p.ctrl.Paused
			p.mu.Unlock()
			if p.playing {
				p.playBtn.SetIcon(theme.MediaPauseIcon())
			} else {
				p.playBtn.SetIcon(theme.MediaPlayIcon())
			}
		}
	})
	p.playBtn.Disable()

	urlEntry := widget.NewEntry()
	urlEntry.SetPlaceHolder("Buraya MP3 URL'si yapıştırın...")

	urlBtn := widget.NewButton("URL'den Oynat", func() {
		if urlEntry.Text != "" {
			go p.loadMedia(urlEntry.Text)
		}
	})

	// OPTİMİZASYON: DEĞİŞİKLİK BURADA. Masaüstü ortamının (KDE/GNOME vb.) kendi yerel penceresini açar.
	fileBtn := widget.NewButtonWithIcon("Dosya Seç", theme.FileIcon(), func() {
		// Dialog ana pencereyi dondurmasın diye ayrı bir goroutine'de çalıştırıyoruz
		go func() {
			path, err := zenity.SelectFile(
				zenity.Title("Bir MP3 Dosyası Seçin"),
						       zenity.FileFilter{
							       Name:     "MP3 Ses Dosyaları (*.mp3)",
						       Patterns: []string{"*.mp3"},
						       },
			)
			if err != nil {
				// Kullanıcı pencereyi kapattıysa veya iptal ettiyse sessizce çık
				return
			}

			p.mu.Lock()
			p.playlist = append(p.playlist, path)
			p.mu.Unlock()

			p.playlistUI.Refresh()
			p.loadMedia(path)
		}()
	})

	p.playlistUI = widget.NewList(
		func() int { return len(p.playlist) },
				      func() fyne.CanvasObject { return widget.NewLabel("Şarkı Adı") },
				      func(id widget.ListItemID, o fyne.CanvasObject) {
					      o.(*widget.Label).SetText(getFileName(p.playlist[id]))
				      },
	)
	p.playlistUI.OnSelected = func(id widget.ListItemID) {
		go p.loadMedia(p.playlist[id])
	}

	topControls := container.NewVBox(
		p.statusLabel,
		container.NewBorder(nil, nil, nil, urlBtn, urlEntry),
					 container.NewHBox(p.playBtn, fileBtn),
					 widget.NewSeparator(),
	)

	equalizerUI := p.createEqualizerUI()

	rightPanel := container.NewVBox(
		volumeUI,
		equalizerUI,
	)

	mainContent := container.NewBorder(topControls, nil, rightPanel, nil, p.playlistUI)

	myWindow.SetContent(mainContent)
	myWindow.ShowAndRun()
}
