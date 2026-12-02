package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"tuxa.ge/finance/internal/device"
)

// Over-the-air updates for the own Android app: deploy/deploy-app.ps1 puts
// the signed release APK and Gradle's output-metadata.json in AppDir; paired
// phones ask for the version and download the APK with signed requests.
// Android itself refuses an update not signed with the installed app's key.

const (
	appAPK  = "finance.apk"
	appMeta = "output-metadata.json"
)

type appRelease struct {
	VersionCode int64  `json:"version_code"` // 0 = none published
	VersionName string `json:"version_name"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
}

// release reads what's published, hashing the APK once per file version.
func (s *Server) release() (appRelease, error) {
	if s.AppDir == "" {
		return appRelease{}, nil
	}
	b, err := os.ReadFile(filepath.Join(s.AppDir, appMeta))
	if os.IsNotExist(err) {
		return appRelease{}, nil
	}
	if err != nil {
		return appRelease{}, err
	}
	var meta struct {
		ApplicationID string `json:"applicationId"`
		Elements      []struct {
			VersionCode int64  `json:"versionCode"`
			VersionName string `json:"versionName"`
		} `json:"elements"`
	}
	if err := json.Unmarshal(b, &meta); err != nil || len(meta.Elements) == 0 {
		return appRelease{}, nil
	}
	fi, err := os.Stat(filepath.Join(s.AppDir, appAPK))
	if os.IsNotExist(err) {
		return appRelease{}, nil
	}
	if err != nil {
		return appRelease{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.apkSum == "" || !s.apkTime.Equal(fi.ModTime()) || s.apkSize != fi.Size() {
		f, err := os.Open(filepath.Join(s.AppDir, appAPK))
		if err != nil {
			return appRelease{}, err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return appRelease{}, err
		}
		s.apkSum, s.apkTime, s.apkSize = hex.EncodeToString(h.Sum(nil)), fi.ModTime(), fi.Size()
	}
	e := meta.Elements[0]
	return appRelease{VersionCode: e.VersionCode, VersionName: e.VersionName, Size: s.apkSize, SHA256: s.apkSum}, nil
}

// appUpdate answers which app version the server has.
func (s *Server) appUpdate(w http.ResponseWriter, _ *http.Request, _ device.Device, _ []byte) {
	rel, err := s.release()
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rel)
}

// appUpdateAPK sends the published APK.
func (s *Server) appUpdateAPK(w http.ResponseWriter, r *http.Request, _ device.Device, _ []byte) {
	rel, err := s.release()
	if err != nil {
		s.fail(w, err)
		return
	}
	if rel.VersionCode == 0 {
		appError(w, http.StatusNotFound, "no_release", "no app version is published")
		return
	}
	f, err := os.Open(filepath.Join(s.AppDir, appAPK))
	if err != nil {
		s.fail(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("X-Content-SHA256", rel.SHA256)
	http.ServeContent(w, r, "", time.Time{}, f)
}
