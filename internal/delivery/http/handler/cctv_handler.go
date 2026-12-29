package handler

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"byone-arena/internal/cctv"
	"byone-arena/internal/domain/entity"
	"byone-arena/pkg/audit"
	"byone-arena/pkg/response"
	"byone-arena/pkg/validator"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CCTVHandler mengelola registry kamera IP dan endpoint snapshot live view.
type CCTVHandler struct {
	db          *gorm.DB
	validator   *validator.Validator
	cipher      *cctv.Cipher
	manager     *cctv.Manager
	ffprobePath string
}

// NewCCTVHandler membuat handler CCTV.
func NewCCTVHandler(
	db *gorm.DB,
	v *validator.Validator,
	cipher *cctv.Cipher,
	manager *cctv.Manager,
	ffprobePath string,
) *CCTVHandler {
	if strings.TrimSpace(ffprobePath) == "" {
		ffprobePath = "ffprobe"
	}
	return &CCTVHandler{
		db:          db,
		validator:   v,
		cipher:      cipher,
		manager:     manager,
		ffprobePath: ffprobePath,
	}
}

type cctvCameraRequest struct {
	Name       string `json:"name"       validate:"required,min=2,max=100"`
	Location   string `json:"location"   validate:"max=150"`
	Host       string `json:"host"       validate:"required,max=255"`
	Port       int    `json:"port"       validate:"required,min=1,max=65535"`
	Username   string `json:"username"   validate:"max=100"`
	Password   string `json:"password"   validate:"max=200"`
	StreamPath string `json:"streamPath" validate:"required,max=255"`
	Enabled    *bool  `json:"enabled"`
}

type cctvTestRequest struct {
	ID       string `json:"id"       validate:"omitempty,uuid"`
	Host     string `json:"host"     validate:"required,max=255"`
	Port     int    `json:"port"     validate:"required,min=1,max=65535"`
	Username string `json:"username" validate:"max=100"`
	Password string `json:"password" validate:"max=200"`
	Path     string `json:"path"     validate:"required,max=255"`
}

type cctvCameraDTO struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Location    string    `json:"location"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	Username    string    `json:"username"`
	HasPassword bool      `json:"hasPassword"`
	StreamPath  string    `json:"streamPath"`
	Enabled     bool      `json:"enabled"`
	SortOrder   int       `json:"sortOrder"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

var cameraHostPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// List godoc
// @Summary      Daftar kamera CCTV
// @Tags         CCTV
// @Security     BearerAuth
// @Router       /api/v1/cctv/cameras [get]
func (h *CCTVHandler) List(c *fiber.Ctx) error {
	var cameras []entity.CCTVCamera
	if err := h.db.WithContext(c.Context()).
		Order("sort_order ASC, name ASC").
		Find(&cameras).Error; err != nil {
		return response.InternalServerError(c, "Gagal mengambil daftar kamera CCTV")
	}
	out := make([]cctvCameraDTO, 0, len(cameras))
	for _, cam := range cameras {
		out = append(out, toCCTVDTO(cam))
	}
	return response.OK(c, "Daftar kamera CCTV", out)
}

// Create godoc
// @Summary      Tambah kamera CCTV
// @Tags         CCTV
// @Security     BearerAuth
// @Router       /api/v1/cctv/cameras [post]
func (h *CCTVHandler) Create(c *fiber.Ctx) error {
	req := new(cctvCameraRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	host, port, err := normalizeCameraHost(req.Host, req.Port)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	mainPath, err := normalizeCameraPath(req.StreamPath)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	username := strings.TrimSpace(req.Username)
	if username == "" && req.Password != "" {
		username = "admin"
	}
	enc, err := h.cipher.Encrypt(req.Password)
	if err != nil {
		return response.InternalServerError(c, "Gagal menyimpan kredensial kamera")
	}

	var maxOrder int
	h.db.WithContext(c.Context()).Model(&entity.CCTVCamera{}).
		Select("COALESCE(MAX(sort_order), 0)").Scan(&maxOrder)

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	now := time.Now()
	cam := entity.CCTVCamera{
		Name:        strings.TrimSpace(req.Name),
		Location:    strings.TrimSpace(req.Location),
		Host:        host,
		Port:        port,
		Username:    username,
		PasswordEnc: enc,
		StreamPath:  mainPath,
		Enabled:     enabled,
		SortOrder:   maxOrder + 1,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := h.db.WithContext(c.Context()).Create(&cam).Error; err != nil {
		return response.InternalServerError(c, "Gagal menyimpan kamera CCTV")
	}
	audit.Log(h.db, c, "cctv.create", "cctv_camera", &cam.ID, map[string]any{
		"name": cam.Name, "host": cam.Host, "port": cam.Port,
		"location": cam.Location, "enabled": cam.Enabled,
	})
	return response.Created(c, "Kamera CCTV ditambahkan", toCCTVDTO(cam))
}

// Update godoc
// @Summary      Ubah kamera CCTV
// @Tags         CCTV
// @Security     BearerAuth
// @Router       /api/v1/cctv/cameras/{id} [put]
func (h *CCTVHandler) Update(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "ID kamera tidak valid")
	}
	var existing entity.CCTVCamera
	if err := h.db.WithContext(c.Context()).First(&existing, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return response.NotFound(c, "Kamera CCTV tidak ditemukan")
		}
		return response.InternalServerError(c, "Gagal mengambil kamera CCTV")
	}

	req := new(cctvCameraRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}
	host, port, err := normalizeCameraHost(req.Host, req.Port)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	mainPath, err := normalizeCameraPath(req.StreamPath)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	username := strings.TrimSpace(req.Username)
	if username == "" && req.Password != "" {
		username = "admin"
	}

	updates := map[string]any{
		"name":        strings.TrimSpace(req.Name),
		"location":    strings.TrimSpace(req.Location),
		"host":        host,
		"port":        port,
		"username":    username,
		"stream_path": mainPath,
		"updated_at":  time.Now(),
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	// Password kosong pada edit berarti "jangan ubah".
	if req.Password != "" {
		enc, err := h.cipher.Encrypt(req.Password)
		if err != nil {
			return response.InternalServerError(c, "Gagal menyimpan kredensial kamera")
		}
		updates["password_enc"] = enc
	}

	if err := h.db.WithContext(c.Context()).Model(&entity.CCTVCamera{}).
		Where("id = ?", id).Updates(updates).Error; err != nil {
		return response.InternalServerError(c, "Gagal memperbarui kamera CCTV")
	}
	h.manager.StopCamera(id.String())

	var cam entity.CCTVCamera
	if err := h.db.WithContext(c.Context()).First(&cam, "id = ?", id).Error; err != nil {
		return response.InternalServerError(c, "Gagal membaca kamera CCTV")
	}
	audit.Log(h.db, c, "cctv.update", "cctv_camera", &id, map[string]any{
		"name": cam.Name, "host": cam.Host, "port": cam.Port,
		"location": cam.Location, "enabled": cam.Enabled,
		"passwordChanged": req.Password != "",
	})
	return response.OK(c, "Kamera CCTV diperbarui", toCCTVDTO(cam))
}

// Delete godoc
// @Summary      Hapus kamera CCTV
// @Tags         CCTV
// @Security     BearerAuth
// @Router       /api/v1/cctv/cameras/{id} [delete]
func (h *CCTVHandler) Delete(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "ID kamera tidak valid")
	}
	res := h.db.WithContext(c.Context()).
		Delete(&entity.CCTVCamera{}, "id = ?", id)
	if res.Error != nil {
		return response.InternalServerError(c, "Gagal menghapus kamera CCTV")
	}
	if res.RowsAffected == 0 {
		return response.NotFound(c, "Kamera CCTV tidak ditemukan")
	}
	h.manager.StopCamera(id.String())
	audit.Log(h.db, c, "cctv.delete", "cctv_camera", &id, nil)
	return response.OK(c, "Kamera CCTV dihapus", nil)
}

// Snapshot godoc
// @Summary      Frame terbaru kamera CCTV (JPEG)
// @Description  Polling ringan untuk live view. Password kamera tidak pernah
// @Description  dikirim ke client; server yang menarik stream RTSP.
// @Tags         CCTV
// @Security     BearerAuth
// @Router       /api/v1/cctv/cameras/{id}/snapshot [get]
func (h *CCTVHandler) Snapshot(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return response.BadRequest(c, "ID kamera tidak valid")
	}
	var cam entity.CCTVCamera
	if err := h.db.WithContext(c.Context()).First(&cam, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return response.NotFound(c, "Kamera CCTV tidak ditemukan")
		}
		return response.InternalServerError(c, "Gagal mengambil kamera CCTV")
	}
	if !cam.Enabled {
		return response.Conflict(c, "Kamera CCTV sedang dinonaktifkan")
	}

	password, err := h.cipher.Decrypt(cam.PasswordEnc)
	if err != nil {
		return response.InternalServerError(c,
			"Kredensial kamera tidak dapat dibaca. Simpan ulang password kamera.")
	}

	src := cctv.Source{
		ID:       cam.ID.String(),
		URL:      buildRTSPURL(cam.Host, cam.Port, cam.Username, password, cam.StreamPath),
		FPS:      10,
		MaxWidth: 1280,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	frame, err := h.manager.GetFrame(ctx, src)
	if err != nil {
		return response.Conflict(c,
			"Kamera belum dapat dihubungi. Periksa IP, port, path, dan password kamera.")
	}

	c.Set("Content-Type", "image/jpeg")
	c.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	c.Set("Pragma", "no-cache")
	c.Set("X-Content-Type-Options", "nosniff")
	return c.Send(frame)
}

// Test godoc
// @Summary      Tes koneksi kamera CCTV
// @Description  Membuka RTSP dengan ffprobe memakai nilai form (belum disimpan).
// @Tags         CCTV
// @Security     BearerAuth
// @Router       /api/v1/cctv/test [post]
func (h *CCTVHandler) Test(c *fiber.Ctx) error {
	req := new(cctvTestRequest)
	if err := c.BodyParser(req); err != nil {
		return response.BadRequest(c, "Format request tidak valid")
	}
	if err := h.validator.ValidateStruct(req); err != nil {
		return response.BadRequest(c, validator.FormatError(err))
	}

	// Saat edit, password kosong berarti memakai password tersimpan.
	var stored *entity.CCTVCamera
	if req.ID != "" {
		id, err := uuid.Parse(req.ID)
		if err == nil {
			var cam entity.CCTVCamera
			if h.db.WithContext(c.Context()).First(&cam, "id = ?", id).Error == nil {
				stored = &cam
			}
		}
	}
	if stored != nil {
		if req.Host == "" {
			req.Host = stored.Host
		}
		if req.Port == 0 {
			req.Port = stored.Port
		}
		if req.Username == "" {
			req.Username = stored.Username
		}
		if req.Path == "" {
			req.Path = stored.StreamPath
		}
	}
	host, port, err := normalizeCameraHost(req.Host, req.Port)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	path, err := normalizeCameraPath(req.Path)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}
	password := req.Password
	if password == "" && stored != nil {
		password, err = h.cipher.Decrypt(stored.PasswordEnc)
		if err != nil {
			return response.BadRequest(c,
				"Password tersimpan tidak dapat dibaca. Isi ulang password kamera.")
		}
	}
	username := strings.TrimSpace(req.Username)
	if username == "" && password != "" {
		username = "admin"
	}

	probe, probeErr := cctv.Probe(c.Context(), h.ffprobePath,
		buildRTSPURL(host, port, username, password, path))
	data := fiber.Map{
		"ok":    probeErr == nil,
		"host":  host,
		"port":  port,
		"path":  path,
		"fps":   0,
		"codec": "",
	}
	if probeErr != nil {
		data["message"] = "Kamera tidak dapat dihubungi: " + probeErr.Error()
		return response.OK(c, "Tes koneksi selesai", data)
	}
	data["codec"] = probe.Codec
	data["codecLabel"] = codecLabel(probe.Codec)
	data["width"] = probe.Width
	data["height"] = probe.Height
	data["fps"] = probe.FPS
	data["message"] = fmt.Sprintf("Terhubung: %s %d×%d @ %.0f fps",
		codecLabel(probe.Codec), probe.Width, probe.Height, probe.FPS)
	return response.OK(c, "Kamera terhubung", data)
}

func toCCTVDTO(cam entity.CCTVCamera) cctvCameraDTO {
	return cctvCameraDTO{
		ID:          cam.ID,
		Name:        cam.Name,
		Location:    cam.Location,
		Host:        cam.Host,
		Port:        cam.Port,
		Username:    cam.Username,
		HasPassword: cam.PasswordEnc != "",
		StreamPath:  cam.StreamPath,
		Enabled:     cam.Enabled,
		SortOrder:   cam.SortOrder,
		CreatedAt:   cam.CreatedAt,
		UpdatedAt:   cam.UpdatedAt,
	}
}

func normalizeCameraHost(raw string, port int) (string, int, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", 0, errors.New("IP/host kamera wajib diisi")
	}
	// Terima "192.168.100.64:554" agar pengguna bisa menyalin alamat lengkap.
	if h, p, err := net.SplitHostPort(host); err == nil {
		host = h
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			port = parsed
		}
	}
	host = strings.Trim(host, "[]")
	if strings.ContainsAny(host, " /\\@") || strings.Contains(host, "://") {
		return "", 0, errors.New("IP/host tidak valid (jangan sertakan rtsp:// atau path)")
	}
	if net.ParseIP(host) == nil && !cameraHostPattern.MatchString(host) {
		return "", 0, errors.New("IP/host kamera tidak valid")
	}
	if port == 0 {
		port = 554
	}
	if port < 1 || port > 65535 {
		return "", 0, errors.New("port kamera harus 1-65535")
	}
	return host, port, nil
}

func normalizeCameraPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		p = "/onvif1"
	}
	if strings.ContainsAny(p, " \t\r\n") {
		return "", errors.New("path stream tidak boleh mengandung spasi")
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if len(p) > 255 {
		return "", errors.New("path stream terlalu panjang")
	}
	return p, nil
}

func buildRTSPURL(host string, port int, username, password, path string) string {
	u := &url.URL{
		Scheme: "rtsp",
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
	}
	if i := strings.IndexByte(path, '?'); i >= 0 {
		u.Path = path[:i]
		u.RawQuery = path[i+1:]
	} else {
		u.Path = path
	}
	if username != "" || password != "" {
		u.User = url.UserPassword(username, password)
	}
	return u.String()
}

func codecLabel(codec string) string {
	switch strings.ToLower(codec) {
	case "hevc", "h265":
		return "H.265"
	case "h264", "avc":
		return "H.264"
	case "mjpeg":
		return "MJPEG"
	default:
		if codec == "" {
			return "Video"
		}
		return strings.ToUpper(codec)
	}
}
