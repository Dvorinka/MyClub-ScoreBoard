package main

import (
    "bufio"
    "bytes"
    "context"
    "encoding/json"
    "fmt"
    "image"
    _ "image/gif"
    _ "image/jpeg"
    "image/png"
    "io"
    "log"
    "mime/multipart"
    "net/http"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "sync"
    "sync/atomic"
    "time"
)

type Scoreboard struct {
    HomeName       string `json:"homeName"`
    HomeLogo       string `json:"homeLogo"`
    HomeScore      int    `json:"homeScore"`
    AwayName       string `json:"awayName"`
    AwayLogo       string `json:"awayLogo"`
    AwayScore      int    `json:"awayScore"`
    HomeFouls      int    `json:"homeFouls"`
    AwayFouls      int    `json:"awayFouls"`
    Timer          string `json:"timer"`
    Running        bool   `json:"running"`
    HalfLength     int    `json:"halfLength"` // v minutách
    Theme          string `json:"theme"`
    HomeShort      string `json:"homeShort"`
    AwayShort      string `json:"awayShort"`
    PrimaryColor   string `json:"primaryColor"`
    SecondaryColor string `json:"secondaryColor"`
    SidesFlipped   bool   `json:"sidesFlipped"`
    Half           int    `json:"half"`
    QRShowEveryMinutes     int `json:"qrEvery"`    // how often to show (minutes)
    QRShowDurationSeconds  int `json:"qrDuration"` // how long to show (seconds)
}

// listSponsorsHandler returns list of sponsor logo URLs under /uploads/sponsors
func listSponsorsHandler(w http.ResponseWriter, r *http.Request) {
    entries, err := os.ReadDir("uploads/sponsors")
    if err != nil {
        http.Error(w, "Nelze číst složku uploads/sponsors", http.StatusInternalServerError)
        return
    }
    var out []string
    for _, e := range entries {
        if e.IsDir() { continue }
        name := e.Name()
        lower := strings.ToLower(name)
        if strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg") || strings.HasSuffix(lower, ".gif") || strings.HasSuffix(lower, ".webp") || strings.HasSuffix(lower, ".svg") {
            out = append(out, "/uploads/sponsors/"+name)
        }
    }
    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(out)
}

// sanitizeAndWriteLogo trims white/transparent borders, preserves color, resizes to fixed height (64px), and writes PNG to outPath.
func sanitizeAndWriteLogo(data []byte, outPath string) error {
    img, _, err := image.Decode(bytes.NewReader(data))
    if err != nil {
        return err
    }
    b := img.Bounds()
    minX, minY := b.Max.X, b.Max.Y
    maxX, maxY := b.Min.X, b.Min.Y
    // detect content: non-near-white with alpha > threshold
    for y := b.Min.Y; y < b.Max.Y; y++ {
        for x := b.Min.X; x < b.Max.X; x++ {
            r, g, bl, a := img.At(x, y).RGBA()
            if a <= 0x10 { // near transparent
                continue
            }
            rr, gg, bb := uint8(r>>8), uint8(g>>8), uint8(bl>>8)
            if rr > 245 && gg > 245 && bb > 245 { // nearly white background
                continue
            }
            if x < minX { minX = x }
            if y < minY { minY = y }
            if x > maxX { maxX = x }
            if y > maxY { maxY = y }
        }
    }
    if minX >= maxX || minY >= maxY {
        // fallback to full image
        minX, minY = b.Min.X, b.Min.Y
        maxX, maxY = b.Max.X-1, b.Max.Y-1
    }
    cw, ch := maxX-minX+1, maxY-minY+1
    // copy cropped region to NRGBA
    nrgba := image.NewNRGBA(image.Rect(0, 0, cw, ch))
    for y := 0; y < ch; y++ {
        for x := 0; x < cw; x++ {
            nrgba.Set(x, y, img.At(minX+x, minY+y))
        }
    }
    // keep original colors (no grayscale conversion)
    // resize to 64px height using simple nearest-neighbor
    targetH := 64
    if ch != targetH {
        targetW := int(float64(cw) * float64(targetH) / float64(ch))
        if targetW < 1 { targetW = 1 }
        resized := image.NewNRGBA(image.Rect(0, 0, targetW, targetH))
        for y2 := 0; y2 < targetH; y2++ {
            srcY := y2 * ch / targetH
            for x2 := 0; x2 < targetW; x2++ {
                srcX := x2 * cw / targetW
                c := nrgba.NRGBAAt(srcX, srcY)
                resized.SetNRGBA(x2, y2, c)
            }
        }
        nrgba = resized
    }
    // write PNG
    f, err := os.Create(outPath)
    if err != nil {
        return err
    }
    defer f.Close()
    return png.Encode(f, nrgba)
}

// uploadSponsorsHandler accepts multipart form files under field name "files" (or single "file")
func uploadSponsorsHandler(w http.ResponseWriter, r *http.Request) {
    if err := r.ParseMultipartForm(200 << 20); err != nil { // 200MB
        http.Error(w, "Neplatný upload", http.StatusBadRequest)
        return
    }
    saved := 0
    // try multiple files
    if r.MultipartForm != nil {
        files := r.MultipartForm.File["files"]
        if len(files) == 0 {
            // fallback to single
            if f, hdr, err := r.FormFile("file"); err == nil {
                f.Close()
                files = []*multipart.FileHeader{hdr}
            }
        }
        for _, hdr := range files {
            if hdr == nil { continue }
            src, err := hdr.Open()
            if err != nil { continue }
            // Do not defer in a loop to avoid exhausting file descriptors with many files
            // Try to sanitize image (crop whitespace, grayscale, scale), fallback to raw copy
            name := sanitizeFilename(hdr.Filename)
            if name == "" { name = fmt.Sprintf("sponsor-%d", time.Now().UnixNano()) }
            // Always store as PNG after sanitize
            base := name
            if i := strings.LastIndex(name, "."); i >= 0 { base = name[:i] }
            outName := ensureUniqueFilename("uploads/sponsors", base+".png")
            outPath := filepath.Join("uploads", "sponsors", outName)

            var buf bytes.Buffer
            if _, err := io.Copy(&buf, src); err == nil {
                if err := sanitizeAndWriteLogo(buf.Bytes(), outPath); err == nil {
                    saved++
                } else {
                    // Fallback: write original bytes with original extension
                    rawName := ensureUniqueFilename("uploads/sponsors", name)
                    rawPath := filepath.Join("uploads", "sponsors", rawName)
                    _ = os.WriteFile(rawPath, buf.Bytes(), 0644)
                    saved++
                }
            }
            src.Close()
        }
    }
    w.Header().Set("Content-Type", "application/json")
    io.WriteString(w, fmt.Sprintf(`{"saved":%d}`, saved))
}

// deleteSponsorHandler deletes a sponsor logo by filename (?name=)
func deleteSponsorHandler(w http.ResponseWriter, r *http.Request) {
    name := sanitizeFilename(r.URL.Query().Get("name"))
    if name == "" {
        http.Error(w, "Chybí parametr name", http.StatusBadRequest)
        return
    }
    // ensure path is within uploads/sponsors
    path := filepath.Join("uploads", "sponsors", name)
    if !fileExists(path) {
        http.Error(w, "Soubor neexistuje", http.StatusNotFound)
        return
    }
    if err := os.Remove(path); err != nil {
        http.Error(w, "Nelze odstranit", http.StatusInternalServerError)
        return
    }
    w.WriteHeader(http.StatusOK)
}

// getQRHandler returns the current QR image URL if present
func getQRHandler(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "application/json")
    path := "uploads/qr.png"
    if fileExists(path) {
        io.WriteString(w, `{"qr":"/uploads/qr.png"}`)
        return
    }
    io.WriteString(w, `{"qr":""}`)
}

// uploadQRHandler accepts a single file and stores/overwrites uploads/qr.png
func uploadQRHandler(w http.ResponseWriter, r *http.Request) {
    if err := r.ParseMultipartForm(10 << 20); err != nil {
        http.Error(w, "Neplatný upload", http.StatusBadRequest)
        return
    }
    file, _, err := r.FormFile("file")
    if err != nil {
        http.Error(w, "Soubor nebyl nahrán (pole 'file')", http.StatusBadRequest)
        return
    }
    defer file.Close()
    // ensure uploads directory exists
    _ = os.MkdirAll("uploads", 0755)
    out, err := os.Create("uploads/qr.png")
    if err != nil {
        http.Error(w, "Nelze uložit QR", http.StatusInternalServerError)
        return
    }
    defer out.Close()
    if _, err := io.Copy(out, file); err != nil {
        http.Error(w, "Chyba uložení QR", http.StatusInternalServerError)
        return
    }
    w.WriteHeader(http.StatusOK)
}

// helpers
func fileExists(p string) bool {
    if _, err := os.Stat(p); err == nil { return true }
    return false
}

// ensureUniqueFilename ensures name does not collide within dir, adding -1, -2 etc.
func ensureUniqueFilename(dir, name string) string {
    base := name
    ext := ""
    if i := strings.LastIndex(name, "."); i >= 0 {
        base = name[:i]
        ext = name[i:]
    }
    try := name
    idx := 1
    for fileExists(filepath.Join(dir, try)) {
        try = fmt.Sprintf("%s-%d%s", base, idx, ext)
        idx++
    }
    return try
}

// saveHandler saves current state to saved/<filename>.json
// Accepts: POST JSON {"filename":"custom-name"} or query ?filename=custom-name
// If filename is empty, uses timestamp "state-YYYYMMDD-HHMMSS.json"
func saveHandler(w http.ResponseWriter, r *http.Request) {
    type req struct{ Filename string `json:"filename"` }
    q := req{Filename: r.URL.Query().Get("filename")}
    if q.Filename == "" && r.Body != nil {
        _ = json.NewDecoder(r.Body).Decode(&q)
    }
    name := normalizeSaveFilename(q.Filename)
    if name == "" {
        name = time.Now().Format("20060102-150405") + ".json"
    }
    if isReservedSaveFilename(name) {
        http.Error(w, "Tento název je vyhrazený", http.StatusBadRequest)
        return
    }
    path := "saved/" + name
    stateMu.Lock()
    data, _ := json.MarshalIndent(state, "", "  ")
    stateMu.Unlock()
    if err := os.WriteFile(path, data, 0644); err != nil {
        http.Error(w, "Uložení selhalo", http.StatusInternalServerError)
        return
    }
    w.Header().Set("Content-Type", "application/json")
    io.WriteString(w, fmt.Sprintf(`{"saved":"%s"}`, name))
}

// listSavesHandler returns list of .json files in /saved
func listSavesHandler(w http.ResponseWriter, r *http.Request) {
    entries, err := os.ReadDir("saved")
    if err != nil {
        http.Error(w, "Nelze číst složku saved", http.StatusInternalServerError)
        return
    }
    var out []string
    for _, e := range entries {
        if e.IsDir() { continue }
        name := e.Name()
        if strings.HasSuffix(strings.ToLower(name), ".json") && !isReservedSaveFilename(name) {
            out = append(out, name)
        }
    }
    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(out)
}

// loadSavedHandler loads state from /saved/<filename>
func loadSavedHandler(w http.ResponseWriter, r *http.Request) {
    filename := normalizeSaveFilename(r.URL.Query().Get("filename"))
    if filename == "" {
        http.Error(w, "Chybí parametr filename", http.StatusBadRequest)
        return
    }
    if isReservedSaveFilename(filename) {
        http.Error(w, "Tento soubor není uložený stav", http.StatusBadRequest)
        return
    }
    path := "saved/" + filename
    data, err := os.ReadFile(path)
    if err != nil {
        http.Error(w, "Soubor nenalezen", http.StatusNotFound)
        return
    }
    var imported Scoreboard
    if err := json.Unmarshal(data, &imported); err != nil {
        http.Error(w, "Neplatný JSON", http.StatusBadRequest)
        return
    }

    if syncIsOn() {
        cfg, _ := getSyncStatus()
        target := strings.TrimRight(cfg.Source, "/") + "/api/import"
        resp, err := httpClient.Post(target, "application/json", bytes.NewReader(data))
        if err != nil {
            http.Error(w, "Sync zdroj nedostupný: "+err.Error(), http.StatusBadGateway)
            return
        }
        defer resp.Body.Close()
        if resp.StatusCode != http.StatusOK {
            http.Error(w, "Sync zdroj vrátil "+resp.Status, http.StatusBadGateway)
            return
        }
    }

    // Přepiš stav jako v importHandler
    stateMu.Lock()
    state = imported
    // Defaults for older saves
    if state.Half <= 0 {
        state.Half = 1
    }
    // Default fouls if missing/negative
    if state.HomeFouls < 0 {
        state.HomeFouls = 0
    }
    if state.HomeFouls > 5 {
        state.HomeFouls = 5
    }
    if state.AwayFouls < 0 {
        state.AwayFouls = 0
    }
    if state.AwayFouls > 5 {
        state.AwayFouls = 5
    }
    if strings.TrimSpace(state.HomeShort) == "" {
        state.HomeShort = makeShort(state.HomeName)
    }
    if strings.TrimSpace(state.AwayShort) == "" {
        state.AwayShort = makeShort(state.AwayName)
    }
    elapsedSeconds = parseTimerToSeconds(state.Timer)
    if state.Running {
        startTime = time.Now().Add(-time.Duration(elapsedSeconds) * time.Second)
    } else {
        startTime = time.Time{}
    }
    stateMu.Unlock()
    broadcast()
    w.WriteHeader(http.StatusOK)
}

// deleteSavedHandler deletes a saved file from /saved/<filename>
func deleteSavedHandler(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodDelete && r.Method != http.MethodPost {
        http.Error(w, "Metoda povolena jen DELETE/POST", http.StatusMethodNotAllowed)
        return
    }
    filename := normalizeSaveFilename(r.URL.Query().Get("filename"))
    if filename == "" {
        http.Error(w, "Chybí parametr filename", http.StatusBadRequest)
        return
    }
    if isReservedSaveFilename(filename) {
        http.Error(w, "Tento soubor není uložený stav", http.StatusBadRequest)
        return
    }
    path := "saved/" + filename
    if err := os.Remove(path); err != nil {
        if os.IsNotExist(err) {
            http.Error(w, "Soubor nenalezen", http.StatusNotFound)
        } else {
            http.Error(w, "Smazání selhalo", http.StatusInternalServerError)
        }
        return
    }
    w.Header().Set("Content-Type", "application/json")
    io.WriteString(w, `{"deleted":"` + filename + `"}`)
}

// renameSavedHandler renames a saved file without changing the live scoreboard state.
func renameSavedHandler(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        http.Error(w, "Metoda povolena jen POST", http.StatusMethodNotAllowed)
        return
    }
    type req struct {
        OldName string `json:"oldName"`
        NewName string `json:"newName"`
    }
    var q req
    if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
        http.Error(w, "Bad JSON", http.StatusBadRequest)
        return
    }
    oldName := normalizeSaveFilename(q.OldName)
    newName := normalizeSaveFilename(q.NewName)
    if oldName == "" || newName == "" {
        http.Error(w, "Chybí název souboru", http.StatusBadRequest)
        return
    }
    if isReservedSaveFilename(oldName) || isReservedSaveFilename(newName) {
        http.Error(w, "Tento název je vyhrazený", http.StatusBadRequest)
        return
    }
    if oldName == newName {
        w.Header().Set("Content-Type", "application/json")
        io.WriteString(w, fmt.Sprintf(`{"renamed":"%s"}`, newName))
        return
    }
    oldPath := "saved/" + oldName
    newPath := "saved/" + newName
    if _, err := os.Stat(newPath); err == nil {
        http.Error(w, "Soubor s tímto názvem už existuje", http.StatusConflict)
        return
    } else if !os.IsNotExist(err) {
        http.Error(w, "Nelze ověřit cílový soubor", http.StatusInternalServerError)
        return
    }
    if err := os.Rename(oldPath, newPath); err != nil {
        if os.IsNotExist(err) {
            http.Error(w, "Soubor nenalezen", http.StatusNotFound)
        } else {
            http.Error(w, "Přejmenování selhalo", http.StatusInternalServerError)
        }
        return
    }
    w.Header().Set("Content-Type", "application/json")
    io.WriteString(w, fmt.Sprintf(`{"renamed":"%s"}`, newName))
}

// swapSidesHandler toggles visual sides flipping only. It does NOT swap team data.
func swapSidesHandler(w http.ResponseWriter, r *http.Request) {
    if proxyToSource(w, r) {
        return
    }
    stateMu.Lock()
    state.SidesFlipped = !state.SidesFlipped
    stateMu.Unlock()
    broadcast()
    w.WriteHeader(http.StatusOK)
}

// startSecondHalfHandler starts the second half without flipping visual sides and continues timer from end of 1st half.
func startSecondHalfHandler(w http.ResponseWriter, r *http.Request) {
    if proxyToSource(w, r) {
        return
    }
    stateMu.Lock()
    // Move to second half and continue from end of first half (no side switching)
    state.Half = 2
    // Ensure elapsedSeconds reflects end of first half
    if elapsedSeconds < state.HalfLength*60 {
        elapsedSeconds = state.HalfLength * 60
    }
    startTime = time.Now().Add(-time.Duration(elapsedSeconds) * time.Second)
    state.Running = true
    state.Timer = fmt.Sprintf("%02d:%02d", elapsedSeconds/60, elapsedSeconds%60)
    stateMu.Unlock()
    broadcast()
    w.WriteHeader(http.StatusOK)
}

// sanitizeFilename keeps only [a-zA-Z0-9-_] and dots, strips path separators
func sanitizeFilename(in string) string {
    in = strings.TrimSpace(in)
    in = strings.ReplaceAll(in, "\\", "")
    in = strings.ReplaceAll(in, "/", "")
    var b strings.Builder
    for _, r := range in {
        if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
            b.WriteRune(r)
        }
    }
    return b.String()
}

func normalizeSaveFilename(in string) string {
    name := sanitizeFilename(in)
    if name == "" {
        return ""
    }
    if !strings.HasSuffix(strings.ToLower(name), ".json") {
        name += ".json"
    }
    return name
}

func isReservedSaveFilename(name string) bool {
    return strings.EqualFold(name, "sync.json")
}

// deriveColorsHandler derives average colors from provided image URLs.
// Usage:
// - /api/colors/derive?url=<one-url> -> {"color":"#RRGGBB"}
// - /api/colors/derive?homeLogo=<url>&awayLogo=<url> -> {"primaryColor":"#..","secondaryColor":"#.."}
// Also supports JSON body: {"homeLogo":"...","awayLogo":"..."} or {"url":"..."}
func deriveColorsHandler(w http.ResponseWriter, r *http.Request) {
    type req struct{
        URL string `json:"url"`
        HomeLogo string `json:"homeLogo"`
        AwayLogo string `json:"awayLogo"`
    }
    type singleResp struct{ Color string `json:"color"` }
    type duoResp struct{ PrimaryColor string `json:"primaryColor"`; SecondaryColor string `json:"secondaryColor"` }

    q := req{
        URL: r.URL.Query().Get("url"),
        HomeLogo: r.URL.Query().Get("homeLogo"),
        AwayLogo: r.URL.Query().Get("awayLogo"),
    }
    // If no query params, try JSON body
    if q.URL == "" && q.HomeLogo == "" && q.AwayLogo == "" && r.Body != nil {
        _ = json.NewDecoder(r.Body).Decode(&q)
    }

    w.Header().Set("Content-Type", "application/json")

    if q.URL != "" {
        col, err := averageColorFromURL(q.URL)
        if err != nil {
            http.Error(w, "Nelze načíst obrázek nebo vypočítat barvu.", http.StatusBadRequest)
            return
        }
        json.NewEncoder(w).Encode(singleResp{Color: col})
        return
    }

    if q.HomeLogo != "" || q.AwayLogo != "" {
        var primary, secondary string
        if q.HomeLogo != "" {
            if col, err := averageColorFromURL(q.HomeLogo); err == nil {
                primary = col
            }
        }
        if q.AwayLogo != "" {
            if col, err := averageColorFromURL(q.AwayLogo); err == nil {
                secondary = col
            }
        }
        json.NewEncoder(w).Encode(duoResp{PrimaryColor: primary, SecondaryColor: secondary})
        return
    }

    http.Error(w, "Zadejte prosím ?url= nebo ?homeLogo=&awayLogo=.", http.StatusBadRequest)
}

func averageColorFromURL(u string) (string, error) {
    resp, err := httpClient.Get(u)
    if err != nil {
        return "", err
    }
    defer resp.Body.Close()
    if resp.StatusCode < 200 || resp.StatusCode >= 300 {
        return "", fmt.Errorf("http status %d", resp.StatusCode)
    }
    img, _, err := image.Decode(resp.Body)
    if err != nil {
        return "", err
    }
    return averageHex(img), nil
}

func averageHex(img image.Image) string {
    rect := img.Bounds()
    if rect.Empty() { return "#000000" }
    w := rect.Dx(); h := rect.Dy()
    // sample grid to limit work
    stepX := 1
    stepY := 1
    // aim up to ~160k samples
    for (w/stepX)*(h/stepY) > 160000 {
        if stepX <= stepY { stepX *= 2 } else { stepY *= 2 }
    }
    var rsum, gsum, bsum, count uint64
    for y := rect.Min.Y; y < rect.Max.Y; y += stepY {
        for x := rect.Min.X; x < rect.Max.X; x += stepX {
            cr, cg, cb, ca := img.At(x,y).RGBA()
            if ca < 0x2000 { // skip mostly transparent
                continue
            }
            // RGBA returns 16-bit, convert to 8-bit
            rsum += uint64(cr >> 8)
            gsum += uint64(cg >> 8)
            bsum += uint64(cb >> 8)
            count++
        }
    }
    if count == 0 { return "#000000" }
    r8 := uint8(rsum / count)
    g8 := uint8(gsum / count)
    b8 := uint8(bsum / count)
    return fmt.Sprintf("#%02x%02x%02x", r8, g8, b8)
}

// makeShort derives a 3-letter uppercase abbreviation from a club name.
// Handles basic Czech diacritics by mapping to ASCII and strips non-letters.
func makeShort(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "---"
	}
	name = strings.ToUpper(name)
	repl := strings.NewReplacer(
		"Á", "A", "Ä", "A", "Å", "A", "Â", "A", "À", "A",
		"Č", "C", "Ć", "C", "Ç", "C",
		"Ď", "D",
		"É", "E", "Ě", "E", "È", "E", "Ë", "E", "Ê", "E",
		"Í", "I", "Ì", "I", "Ï", "I", "Î", "I",
		"Ň", "N", "Ń", "N",
		"Ó", "O", "Ö", "O", "Ô", "O", "Ò", "O",
		"Ř", "R",
		"Š", "S", "Ś", "S",
		"Ť", "T",
		"Ú", "U", "Ů", "U", "Ù", "U", "Ü", "U", "Û", "U",
		"Ý", "Y",
		"Ž", "Z",
	)
	name = repl.Replace(name)
	out := make([]rune, 0, 3)
	for _, r := range name {
		if r >= 'A' && r <= 'Z' {
			out = append(out, r)
			if len(out) == 3 {
				break
			}
		}
	}
	for len(out) < 3 {
		out = append(out, '-')
	}
	return string(out)
}

var state = Scoreboard{
    HomeName:       "Domácí",
    HomeLogo:       "",
    HomeScore:      0,
    AwayName:       "Hosté",
    AwayLogo:       "",
    AwayScore:      0,
    HomeFouls:      0,
    AwayFouls:      0,
    Timer:          "00:00",
    Running:        false,
    HalfLength:     45,
    Theme:          "pill",
    HomeShort:      "DOM",
	AwayShort:      "HOS",
	PrimaryColor:   "#1e3a8a",
	SecondaryColor: "#2563eb",
    SidesFlipped:   false,
    Half:           1,
    QRShowEveryMinutes:    5,
    QRShowDurationSeconds: 60,
}

var clients = make(map[chan string]bool)
var mu sync.Mutex
var stateMu sync.Mutex

var startTime time.Time // kdy byl timer naposledy spuštěn
var elapsedSeconds int  // kolik sekund už uběhlo (přičítá se od startTime)
var httpClient = &http.Client{Timeout: 7 * time.Second}
var syncStreamClient = &http.Client{}

func main() {
    // ensure saved directory exists
    _ = os.MkdirAll("saved", 0755)
    // ensure uploads directories exist
    _ = os.MkdirAll("uploads/sponsors", 0755)
	staticFS := http.FileServer(http.Dir("static"))
	// Versioned assets cache immutably; everything else revalidates so deploys show up immediately.
	http.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asset := strings.HasSuffix(r.URL.Path, ".css") || strings.HasSuffix(r.URL.Path, ".js") ||
			strings.HasSuffix(r.URL.Path, ".png") || strings.HasSuffix(r.URL.Path, ".jpg") ||
			strings.HasSuffix(r.URL.Path, ".jpeg") || strings.HasSuffix(r.URL.Path, ".gif") ||
			strings.HasSuffix(r.URL.Path, ".webp") || strings.HasSuffix(r.URL.Path, ".svg")
		if asset && strings.Contains(r.URL.RawQuery, "v=") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		staticFS.ServeHTTP(w, r)
	}))
    // Serve uploads (sponsors logos and QR)
    http.Handle("/uploads/", http.StripPrefix("/uploads/", http.FileServer(http.Dir("uploads"))))
	// Serve control UI from /ovladani/
	http.Handle("/ovladani/", http.StripPrefix("/ovladani/", http.FileServer(http.Dir("ovladani"))))
	// Serve saved files for download/inspection
	http.Handle("/saved/", http.StripPrefix("/saved/", http.FileServer(http.Dir("saved"))))
	// Convenience redirect from /ovladani to /ovladani/
	http.HandleFunc("/ovladani", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ovladani/", http.StatusMovedPermanently)
	})
    // Sponsors overlay page shortcut
    http.HandleFunc("/sponsors", func(w http.ResponseWriter, r *http.Request) {
        http.ServeFile(w, r, "static/sponsors.html")
    })
	http.HandleFunc("/api/state", getState)
	http.HandleFunc("/api/update", updateState)
	http.HandleFunc("/api/stream", stream)
	http.HandleFunc("/api/timer/start", startTimerHandler)
	http.HandleFunc("/api/timer/pause", pauseTimerHandler)
	http.HandleFunc("/api/timer/set", setTimerHandler)
	http.HandleFunc("/api/timer/reset", resetTimerHandler)
	http.HandleFunc("/api/import", importHandler)
	http.HandleFunc("/api/export", exportHandler)
	http.HandleFunc("/api/colors/derive", deriveColorsHandler)
	http.HandleFunc("/api/save", saveHandler)
	http.HandleFunc("/api/saves", listSavesHandler)
	http.HandleFunc("/api/load", loadSavedHandler)
	http.HandleFunc("/api/delete", deleteSavedHandler)
	http.HandleFunc("/api/rename", renameSavedHandler)
	// New: swap sides and start second half
	http.HandleFunc("/api/swapSides", swapSidesHandler)
	http.HandleFunc("/api/timer/secondHalf", startSecondHalfHandler)
    // Sponsors & QR endpoints
    http.HandleFunc("/api/sponsors", listSponsorsHandler)
    http.HandleFunc("/api/sponsors/upload", uploadSponsorsHandler)
    http.HandleFunc("/api/sponsors/delete", deleteSponsorHandler)
    http.HandleFunc("/api/qr", getQRHandler)
    http.HandleFunc("/api/qr/upload", uploadQRHandler)
    http.HandleFunc("/api/sync", syncHandler)

	fmt.Println("Server běží na http://localhost:5000")
	loadSyncConfig()
	go timerLoop()
    go syncLoop()
	log.Fatal(http.ListenAndServe(":5000", nil))
}

// vrátí aktuální stav
func getState(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	stateMu.Lock()
	defer stateMu.Unlock()
	json.NewEncoder(w).Encode(state)
}

// exportHandler returns current state as a downloadable JSON file
func exportHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename=scoreboard-state.json")
	stateMu.Lock()
	defer stateMu.Unlock()
	json.NewEncoder(w).Encode(state)
}

// přijme update z admin panelu
func updateState(w http.ResponseWriter, r *http.Request) {
    if proxyToSource(w, r) {
        return
    }
    var newState Scoreboard
    err := json.NewDecoder(r.Body).Decode(&newState)
    if err != nil {
        http.Error(w, err.Error(), http.StatusBadRequest)
        return
    }

	// Aktualizujeme pouze relevantní pole (vyjma řízení timeru)
	stateMu.Lock()
	state.HomeName = newState.HomeName
	state.HomeLogo = newState.HomeLogo
	state.AwayName = newState.AwayName
	state.AwayLogo = newState.AwayLogo
    state.HomeScore = newState.HomeScore
    state.AwayScore = newState.AwayScore
    // fouls (clamped 0..5)
    clamp := func(v int) int {
        if v < 0 { return 0 }
        if v > 5 { return 5 }
        return v
    }
    state.HomeFouls = clamp(newState.HomeFouls)
    state.AwayFouls = clamp(newState.AwayFouls)
    state.HalfLength = newState.HalfLength
    state.Theme = newState.Theme
    // derive 3-letter shorts from names when not provided or invalid
    hs := strings.ToUpper(strings.TrimSpace(newState.HomeShort))
    as := strings.ToUpper(strings.TrimSpace(newState.AwayShort))
    valid := func(s string) bool {
        if len(s) != 3 { return false }
        for i := 0; i < 3; i++ {
            c := s[i]
            if c < 'A' || c > 'Z' { return false }
        }
        return true
    }
    if valid(hs) {
        state.HomeShort = hs
    } else {
        state.HomeShort = makeShort(state.HomeName)
    }
    if valid(as) {
        state.AwayShort = as
    } else {
        state.AwayShort = makeShort(state.AwayName)
    }
	if newState.PrimaryColor != "" {
		state.PrimaryColor = newState.PrimaryColor
	}
	if newState.SecondaryColor != "" {
		state.SecondaryColor = newState.SecondaryColor
	}
	// QR schedule
	if newState.QRShowEveryMinutes > 0 {
		state.QRShowEveryMinutes = newState.QRShowEveryMinutes
	}
	if newState.QRShowDurationSeconds > 0 {
		state.QRShowDurationSeconds = newState.QRShowDurationSeconds
	}
	// Timer a Running se řídí přes dedikované endpointy
	stateMu.Unlock()

	broadcast()
	w.WriteHeader(http.StatusOK)
}

// SSE stream pro overlay
func stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan string, 16)
	mu.Lock()
	clients[ch] = true
	mu.Unlock()

	defer func() {
		mu.Lock()
		delete(clients, ch)
		mu.Unlock()
		close(ch)
	}()

	writeEvent := func(payload string) bool {
		if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
			return false
		}
		w.(http.Flusher).Flush()
		return true
	}

	// po připojení rovnou pošleme aktuální stav
	stateMu.Lock()
	initial, _ := json.Marshal(state)
	stateMu.Unlock()
	if !writeEvent(string(initial)) {
		return
	}

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case msg, ok := <-ch:
			if !ok {
				return
			}
			if !writeEvent(msg) {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprintf(w, ": ping\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func broadcast() {
	stateMu.Lock()
	data, _ := json.Marshal(state)
	stateMu.Unlock()
	mu.Lock()
	defer mu.Unlock()
	for ch := range clients {
		select {
		case ch <- string(data):
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- string(data):
			default:
			}
		}
	}
}

// --- Timer backend ---

func timerLoop() {
    // Higher-frequency ticker to reduce perceived start latency and update when the second actually changes
    ticker := time.NewTicker(200 * time.Millisecond)
    defer ticker.Stop()
    lastSecond := -1
    wasRunning := false
    for range ticker.C {
        if syncIsOn() {
            continue // při zapnutém syncu čas přebíráme ze zdroje
        }
        stateMu.Lock()
        if state.Running {
            // přepočet uplynulého času od startu
            elapsed := time.Since(startTime).Seconds()
            if elapsed < 0 {
                elapsed = 0
            }
            sec := int(elapsed)
            // kontrola konce dle aktuálního poločasu
            maxSeconds := state.HalfLength * 60
            if state.Half >= 2 {
                maxSeconds = state.HalfLength * 120
            }
            if sec >= maxSeconds {
                state.Running = false
                sec = maxSeconds
            }
            // update only when integer seconds changed or when just started running
            if sec != lastSecond || !wasRunning {
                elapsedSeconds = sec
                state.Timer = fmt.Sprintf("%02d:%02d", elapsedSeconds/60, elapsedSeconds%60)
                stateMu.Unlock()
                broadcast()
                lastSecond = sec
                wasRunning = true
                continue
            }
            wasRunning = true
            stateMu.Unlock()
            continue
        }
        // not running
        wasRunning = false
        lastSecond = -1
        stateMu.Unlock()
    }
}

func parseTimerStrict(timer string) (int, bool) {
    // očekáváme tvar MM:SS; minuty mohou být i víceciferné
    parts := strings.Split(timer, ":")
    if len(parts) != 2 || parts[0] == "" || len(parts[0]) > 3 || len(parts[1]) != 2 {
        return 0, false
    }
    for _, r := range parts[0] + parts[1] {
        if r < '0' || r > '9' {
            return 0, false
        }
    }
    m, err1 := strconv.Atoi(parts[0])
    s, err2 := strconv.Atoi(parts[1])
    if err1 != nil || err2 != nil || s >= 60 {
        return 0, false
    }
    return m*60 + s, true
}

func parseTimerToSeconds(timer string) int {
    sec, ok := parseTimerStrict(timer)
    if !ok {
        return 0
    }
    return sec
}

func startTimerHandler(w http.ResponseWriter, r *http.Request) {
    if proxyToSource(w, r) {
        return
    }
    stateMu.Lock()
    // pokud máme nějaký existující čas na state.Timer, vezmeme ho jako výchozí offset
    if state.Timer != "" {
        elapsedSeconds = parseTimerToSeconds(state.Timer)
    }
    startTime = time.Now().Add(-time.Duration(elapsedSeconds) * time.Second)
    if state.Half <= 0 { state.Half = 1 }
    state.Running = true
    // emit immediate update so UI reflects running state without waiting for next tick
    state.Timer = fmt.Sprintf("%02d:%02d", elapsedSeconds/60, elapsedSeconds%60)
    stateMu.Unlock()
    broadcast()
    w.WriteHeader(http.StatusOK)
}

func pauseTimerHandler(w http.ResponseWriter, r *http.Request) {
    if proxyToSource(w, r) {
        return
    }
    stateMu.Lock()
    // fixujeme dosavadní elapsedSeconds
    if state.Running {
        elapsed := time.Since(startTime).Seconds()
        if elapsed < 0 {
            elapsed = 0
        }
        elapsedSeconds = int(elapsed)
    }
    state.Running = false
    // zaktualizujeme zobrazený čas
    state.Timer = fmt.Sprintf("%02d:%02d", elapsedSeconds/60, elapsedSeconds%60)
    stateMu.Unlock()
    broadcast()
    w.WriteHeader(http.StatusOK)
}

func resetTimerHandler(w http.ResponseWriter, r *http.Request) {
    if proxyToSource(w, r) {
        return
    }
	stateMu.Lock()
	state.Running = false
	elapsedSeconds = 0
	startTime = time.Time{}
    state.Timer = "00:00"
    state.Half = 1
	stateMu.Unlock()
	broadcast()
	w.WriteHeader(http.StatusOK)
}

// setTimerHandler manually sets the timer to an arbitrary MM:SS (higher or lower).
// When running, startTime is adjusted so the timer continues from the new value.
func setTimerHandler(w http.ResponseWriter, r *http.Request) {
    if proxyToSource(w, r) {
        return
    }
    type req struct {
        Timer string `json:"timer"`
    }
    var q req
    if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
        http.Error(w, err.Error(), http.StatusBadRequest)
        return
    }
    sec, ok := parseTimerStrict(q.Timer)
    if !ok {
        http.Error(w, "Neplatný formát času MM:SS", http.StatusBadRequest)
        return
    }
	stateMu.Lock()
	elapsedSeconds = sec
	state.Timer = fmt.Sprintf("%02d:%02d", elapsedSeconds/60, elapsedSeconds%60)
	if state.Running {
		startTime = time.Now().Add(-time.Duration(elapsedSeconds) * time.Second)
	} else {
		startTime = time.Time{}
	}
	stateMu.Unlock()
	broadcast()
	w.WriteHeader(http.StatusOK)
}

// --- Import dat ---
func importHandler(w http.ResponseWriter, r *http.Request) {
	if proxyToSource(w, r) {
		return
	}
	// Podpora multipart uploadu i přímého JSON body
	var data []byte
	var err error

	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		file, _, ferr := r.FormFile("file")
		if ferr != nil {
			http.Error(w, "Soubor nebyl nahrán (pole 'file').", http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, err = io.ReadAll(file)
		if err != nil {
			http.Error(w, "Chyba čtení souboru.", http.StatusBadRequest)
			return
		}
	} else {
		data, err = io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Chyba čtení požadavku.", http.StatusBadRequest)
			return
		}
	}

	var imported Scoreboard
	if err := json.Unmarshal(data, &imported); err != nil {
		http.Error(w, "Neplatný JSON.", http.StatusBadRequest)
		return
	}

	// Přepíšeme stav a správně nastavíme timer
	stateMu.Lock()
	state = imported
	// Defaults for older saves
	if state.Half <= 0 { state.Half = 1 }
	// pokud chybí zkratky, odvoď je ze jmen
	if strings.TrimSpace(state.HomeShort) == "" {
		state.HomeShort = makeShort(state.HomeName)
	}
	if strings.TrimSpace(state.AwayShort) == "" {
		state.AwayShort = makeShort(state.AwayName)
	}
	// Defaults for QR schedule
	if state.QRShowEveryMinutes <= 0 { state.QRShowEveryMinutes = 5 }
	if state.QRShowDurationSeconds <= 0 { state.QRShowDurationSeconds = 60 }
	// aktualizace interních proměnných timeru
	elapsedSeconds = parseTimerToSeconds(state.Timer)
	if state.Running {
		// nastavíme startTime tak, aby navazoval na importovaný čas
		startTime = time.Now().Add(-time.Duration(elapsedSeconds) * time.Second)
	} else {
		startTime = time.Time{}
	}
	stateMu.Unlock()

	broadcast()
	w.WriteHeader(http.StatusOK)
}

// --- Sync mód (zrcadlení stavu z jiného Scoreboard serveru) ---

type SyncConfig struct {
    Enabled    bool   `json:"enabled"`
    Source     string `json:"source"`     // interní URL zdroje pro server->server (např. http://127.0.0.1:5555)
    PublicBase string `json:"publicBase"` // veřejná URL zdroje pro přepis cest k logům
}

var (
    syncMu        sync.RWMutex
    syncCfg       = SyncConfig{Enabled: false, Source: "http://127.0.0.1:5555", PublicBase: "https://displej.bizoniuh.cz"}
    syncConnected bool
    syncVersionCh = make(chan struct{})
)

const syncConfigPath = "saved/sync.json"

func loadSyncConfig() {
    data, err := os.ReadFile(syncConfigPath)
    if err != nil {
        return
    }
    var cfg SyncConfig
    if json.Unmarshal(data, &cfg) == nil {
        syncMu.Lock()
        syncCfg = cfg
        syncMu.Unlock()
    }
}

// saveSyncConfigLocked uloží konfiguraci; voláno s drženým syncMu zámkem
func saveSyncConfigLocked() {
    data, _ := json.MarshalIndent(syncCfg, "", "  ")
    _ = os.WriteFile(syncConfigPath, data, 0644)
}

func syncIsOn() bool {
    syncMu.RLock()
    defer syncMu.RUnlock()
    return syncCfg.Enabled && strings.TrimSpace(syncCfg.Source) != ""
}

func getSyncStatus() (SyncConfig, bool) {
    syncMu.RLock()
    defer syncMu.RUnlock()
    return syncCfg, syncConnected
}

func getSyncConfig() (SyncConfig, <-chan struct{}) {
	syncMu.RLock()
	defer syncMu.RUnlock()
	return syncCfg, syncVersionCh
}

func setSyncConnected(v bool) {
    syncMu.Lock()
    syncConnected = v
    syncMu.Unlock()
}

// rewriteAssetURL přepíše relativní cesty assetů (/uploads/...) na veřejnou URL
// zdroje, aby klienti (overlay) načetli loga z hlavního serveru
func rewriteAssetURL(src, publicBase string) string {
    if src == "" || strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "data:") {
        return src
    }
    base := strings.TrimRight(publicBase, "/")
    if base == "" {
        return src
    }
    if !strings.HasPrefix(src, "/") {
        src = "/" + src
    }
    return base + src
}

// syncLoop sleduje zdroj přes SSE, takže změny se aplikují okamžitě bez pravidelného pollování.
func syncLoop() {
	for {
		cfg, versionCh := getSyncConfig()
		if !cfg.Enabled || strings.TrimSpace(cfg.Source) == "" {
			setSyncConnected(false)
			<-versionCh
			continue
		}
		if err := followSyncStream(cfg, versionCh); err != nil {
			setSyncConnected(false)
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case <-versionCh:
		}
	}
}

func followSyncStream(cfg SyncConfig, versionCh <-chan struct{}) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-versionCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				last := time.Unix(0, lastActivity.Load())
				if time.Since(last) > 45*time.Second {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	target := strings.TrimRight(cfg.Source, "/") + "/api/stream"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := syncStreamClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sync stream vrátil %s", resp.Status)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 256*1024)
	for scanner.Scan() {
		lastActivity.Store(time.Now().UnixNano())
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		var peer Scoreboard
		if err := json.Unmarshal([]byte(payload), &peer); err != nil {
			return err
		}
		applySyncedState(peer, cfg.PublicBase)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return fmt.Errorf("sync stream byl ukončen")
}

func applySyncedState(peer Scoreboard, publicBase string) {
	peer.HomeLogo = rewriteAssetURL(peer.HomeLogo, publicBase)
	peer.AwayLogo = rewriteAssetURL(peer.AwayLogo, publicBase)
	stateMu.Lock()
	state = peer
	elapsedSeconds = parseTimerToSeconds(state.Timer)
	if state.Running {
		startTime = time.Now().Add(-time.Duration(elapsedSeconds) * time.Second)
	} else {
		startTime = time.Time{}
	}
	stateMu.Unlock()
	setSyncConnected(true)
	broadcast()
}

// proxyToSource přesměruje požadavek na zdrojový server, pokud je sync zapnutý.
// Vrací true, pokud byl požadavek obsloužen (forwarded) – handler pak končí.
func proxyToSource(w http.ResponseWriter, r *http.Request) bool {
    syncMu.RLock()
    cfg := syncCfg
    on := cfg.Enabled && strings.TrimSpace(cfg.Source) != ""
    syncMu.RUnlock()
    if !on {
        return false
    }
    target := strings.TrimRight(cfg.Source, "/") + r.URL.Path
    if r.URL.RawQuery != "" {
        target += "?" + r.URL.RawQuery
    }
    req, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
    if err != nil {
        http.Error(w, "Sync proxy: "+err.Error(), http.StatusBadGateway)
        return true
    }
    req.Header = r.Header.Clone()
    resp, err := httpClient.Do(req)
    if err != nil {
        http.Error(w, "Sync zdroj nedostupný: "+err.Error(), http.StatusBadGateway)
        return true
    }
    defer resp.Body.Close()
    for k, vs := range resp.Header {
        for _, v := range vs {
            w.Header().Add(k, v)
        }
    }
    w.WriteHeader(resp.StatusCode)
    io.Copy(w, resp.Body)
    return true
}

func syncHandler(w http.ResponseWriter, r *http.Request) {
    if r.Method == http.MethodPost {
        setSyncState(w, r)
        return
    }
    w.Header().Set("Content-Type", "application/json")
    cfg, connected := getSyncStatus()
    json.NewEncoder(w).Encode(map[string]interface{}{
        "enabled":    cfg.Enabled,
        "source":     cfg.Source,
        "publicBase": cfg.PublicBase,
        "connected":  connected,
    })
}

func setSyncState(w http.ResponseWriter, r *http.Request) {
    var req SyncConfig
    if json.NewDecoder(r.Body).Decode(&req) != nil {
        http.Error(w, "Bad JSON", http.StatusBadRequest)
        return
    }
    req.Source = strings.TrimSpace(req.Source)
    req.PublicBase = strings.TrimSpace(req.PublicBase)
    if req.Enabled {
        if req.Source == "" {
            http.Error(w, "Chybí URL zdroje", http.StatusBadRequest)
            return
        }
        base := strings.TrimRight(req.Source, "/")
        // ověř dostupnost zdroje
        resp, err := httpClient.Get(base + "/api/state")
        if err != nil {
            http.Error(w, "Zdroj nedostupný: "+err.Error(), http.StatusBadGateway)
            return
        }
        resp.Body.Close()
        if resp.StatusCode != http.StatusOK {
            http.Error(w, "Zdroj vrátil "+resp.Status, http.StatusBadGateway)
            return
        }
        // ochrana proti zacyklení – zdroj nesmí mít taky zapnutý sync
        if resp2, err := httpClient.Get(base + "/api/sync"); err == nil {
            var peerCfg struct {
                Enabled bool `json:"enabled"`
            }
            json.NewDecoder(resp2.Body).Decode(&peerCfg)
            resp2.Body.Close()
            if peerCfg.Enabled {
                http.Error(w, "Zdroj má zapnutý sync – zapněte sync jen na jedné straně", http.StatusConflict)
                return
            }
        }
        if req.PublicBase == "" {
            req.PublicBase = req.Source
        }
    }
    syncMu.Lock()
    syncCfg.Enabled = req.Enabled
    if req.Source != "" {
        syncCfg.Source = req.Source
    }
    if req.PublicBase != "" {
        syncCfg.PublicBase = req.PublicBase
    }
    syncConnected = false
    close(syncVersionCh)
    syncVersionCh = make(chan struct{})
    saveSyncConfigLocked()
    syncMu.Unlock()
    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(map[string]bool{"enabled": req.Enabled})
}
