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
	"fyne.io/fyne/v2/data/binding"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/gopxl/beep"
	"github.com/gopxl/beep/effects"
	"github.com/gopxl/beep/mp3"
	"github.com/gopxl/beep/speaker"
	"github.com/ncruces/zenity"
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

	// OPTİMİZASYON: Thread çökmesini engelleyen Veri Bağlayıcılar (Data Bindings)
	statusBind   binding.String
	playlistBind binding.StringList

	playBtn      *widget.Button
	equalizer    *Equalizer
	volumeSlider *widget.Slider
	playlist     []string // Sadece dosya yollarını tutmak için
}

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
		// Thread-Safe güncelleme
		p.statusBind.Set("Medya indiriliyor, lütfen bekleyin...")
		resp, err := http.Get(path)
		if err != nil {
			p.statusBind.Set("Bağlantı Hatası: " + err.Error())
			return
		}
		defer resp.Body.Close()

		data, err := io.ReadAll(resp.Body)
		if err != nil {
			p.statusBind.Set("Yükleme Hatası: " + err.Error())
			return
		}
		reader = io.NopCloser(bytes.NewReader(data))
	} else {
		// Yerel dosya kontrolü
		reader, err = os.Open(path)
		if err != nil {
			p.statusBind.Set("Dosya Hatası: " + err.Error())
			return
		}
	}

	s, format, err := mp3.Decode(reader)
	if err != nil {
		p.statusBind.Set("MP3 Formatı Geçersiz")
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

	// Thread-Safe güncelleme
	p.statusBind.Set("Oynatılıyor: " + getFileName(path))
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
	p.equalizer = &Equalizer{}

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

	// 1. STATÜ BİLGİSİ İÇİN DATA BINDING
	p.statusBind = binding.NewString()
	p.statusBind.Set("Bir müzik kaynağı seçin...")
	statusLabel := widget.NewLabelWithData(p.statusBind)

	volumeUI := p.createVolumeUI()

	// Butonu ilk baştan etkinleştiriyoruz. Eğer ctrl boşsa tıklama hata vermez. Goroutine'den Enable/Disable atarak sistemi yormuyoruz.
	p.playBtn = widget.NewButtonWithIcon("Oynat", theme.MediaPlayIcon(), func() {
		p.mu.Lock()
		if p.ctrl != nil {
			p.ctrl.Paused = !p.ctrl.Paused
			p.playing = !p.ctrl.Paused
			if p.playing {
				p.playBtn.SetIcon(theme.MediaPauseIcon())
			} else {
				p.playBtn.SetIcon(theme.MediaPlayIcon())
			}
		}
		p.mu.Unlock()
	})

	urlEntry := widget.NewEntry()
	urlEntry.SetPlaceHolder("Buraya MP3 URL'si yapıştırın...")

	urlBtn := widget.NewButton("URL'den Oynat", func() {
		if urlEntry.Text != "" {
			p.playBtn.SetIcon(theme.MediaPauseIcon()) // UI Thread içinde güvenli
			go p.loadMedia(urlEntry.Text)
		}
	})

	// 2. PLAYLIST İÇİN DATA BINDING (Refresh çökmesini engeller)
	p.playlistBind = binding.NewStringList()

	fileBtn := widget.NewButtonWithIcon("Dosya Seç", theme.FileIcon(), func() {
		go func() {
			path, err := zenity.SelectFile(
				zenity.Title("Bir MP3 Dosyası Seçin"),
						       zenity.FileFilter{
							       Name:     "MP3 Ses Dosyaları (*.mp3)",
						       Patterns: []string{"*.mp3"},
						       },
			)
			if err != nil || path == "" {
				return
			}

			p.mu.Lock()
			p.playlist = append(p.playlist, path)
			p.mu.Unlock()

			// Goroutine içinden liste güncellemesi ancak Binding ile güvenlidir!
			p.playlistBind.Append(getFileName(path))

			p.loadMedia(path)
		}()
	})

	// Data Binding destekli modern liste arayüzü
	playlistUI := widget.NewListWithData(
		p.playlistBind,
		func() fyne.CanvasObject { return widget.NewLabel("Şarkı Adı") },
					     func(i binding.DataItem, o fyne.CanvasObject) {
						     o.(*widget.Label).Bind(i.(binding.String))
					     },
	)
	playlistUI.OnSelected = func(id widget.ListItemID) {
		p.playBtn.SetIcon(theme.MediaPauseIcon()) // UI Thread içinde güvenli
		go p.loadMedia(p.playlist[id])
	}

	topControls := container.NewVBox(
		statusLabel,
		container.NewBorder(nil, nil, nil, urlBtn, urlEntry),
					 container.NewHBox(p.playBtn, fileBtn),
					 widget.NewSeparator(),
	)

	equalizerUI := p.createEqualizerUI()

	rightPanel := container.NewVBox(
		volumeUI,
		equalizerUI,
	)

	mainContent := container.NewBorder(topControls, nil, rightPanel, nil, playlistUI)

	myWindow.SetContent(mainContent)
	myWindow.ShowAndRun()
}
