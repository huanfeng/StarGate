package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"stargate/internal/selfupdate"
	"stargate/internal/version"
)

const selfUpdateJob = "self-update"

type updateView struct {
	Current   string             `json:"current"`
	Supported bool               `json:"supported"`
	Reason    string             `json:"reason,omitempty"`
	Latest    string             `json:"latest,omitempty"` // empty until checked
	Notes     string             `json:"notes,omitempty"`
	URL       string             `json:"url,omitempty"`
	HasUpdate bool               `json:"has_update"`
	Job       *Job               `json:"job,omitempty"`
	Last      *selfupdate.Result `json:"last,omitempty"`
}

func (s *Server) updateMode() (selfupdate.Mode, string, string) {
	exe, err := os.Executable()
	if err != nil {
		return selfupdate.Unsupported, err.Error(), ""
	}
	mode, why := selfupdate.Detect(exe, s.Desktop)
	if mode == selfupdate.Desktop && s.Restart == nil {
		mode, why = selfupdate.Unsupported, "当前运行方式不支持在线更新"
	}
	return mode, why, exe
}

func (s *Server) updateState() updateView {
	mode, why, _ := s.updateMode()
	v := updateView{Current: version.Version, Supported: mode != selfupdate.Unsupported, Reason: why,
		Job: s.jobs.get(selfUpdateJob), Last: selfupdate.LastResult(filepath.Dir(s.St.Path()))}
	s.curMu.Lock()
	rel := s.release
	s.curMu.Unlock()
	if rel != nil {
		v.Latest, v.Notes, v.URL = rel.Version, rel.Notes, rel.URL
		v.HasUpdate = selfupdate.HasUpdate(*rel, version.Version)
	}
	return v
}

func (s *Server) updateStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.updateState(), nil
}

func (s *Server) checkRelease(ctx context.Context) (selfupdate.Release, error) {
	cl, via := s.downloadClient(30 * time.Second)
	rel, err := selfupdate.Latest(ctx, cl)
	if err != nil {
		return rel, fmt.Errorf("检查失败(%s): %w", via, err)
	}
	s.curMu.Lock()
	s.release = &rel
	s.curMu.Unlock()
	return rel, nil
}

func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if _, err := s.checkRelease(ctx); err != nil {
		return nil, err
	}
	return s.updateState(), nil
}

func (s *Server) updateApply(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.startSelfUpdate()
}

// startSelfUpdate downloads the latest release and installs it.
func (s *Server) startSelfUpdate() (Job, error) {
	mode, why, exe := s.updateMode()
	if mode == selfupdate.Unsupported {
		return Job{}, bad(why)
	}
	return s.jobs.start(selfUpdateJob, "更新 StarGate", 0, 15*time.Minute, func(ctx context.Context, p *progress) (string, error) {
		rel, err := s.checkRelease(ctx)
		if err != nil {
			return "", err
		}
		if !selfupdate.HasUpdate(rel, version.Version) {
			return "", errors.New("已是最新版本")
		}
		pr := func(stage string, n, total int64) {
			p.set(func(j *Job) { j.Stage, j.Bytes, j.Size = stage, n, total })
		}
		cl, _ := s.downloadClient(12 * time.Minute)
		bin, err := selfupdate.Fetch(ctx, cl, rel, pr)
		if err != nil {
			return "", err
		}
		pr("安装", 0, -1)
		if mode == selfupdate.Service {
			if err := selfupdate.Trigger(filepath.Dir(s.St.Path()), bin, rel.Version); err != nil {
				return "", err
			}
			return "正在安装 " + rel.Version + ",服务即将重启", nil
		}
		if err := selfupdate.Install(exe, bin, rel.Version); err != nil {
			return "", err
		}
		s.Svc.Logs.Logf("StarGate 已更新到 " + rel.Version + ",正在重启")
		if err := s.Restart(); err != nil {
			return "", fmt.Errorf("已安装 %s,请手动重启: %w", rel.Version, err)
		}
		return "已更新到 " + rel.Version + ",正在重启", nil
	})
}

// CheckUpdate and ApplyUpdate serve the tray menu. CheckUpdate returns the
// newer version, or "" when up to date.
func (s *Server) CheckUpdate() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rel, err := s.checkRelease(ctx)
	if err != nil || !selfupdate.HasUpdate(rel, version.Version) {
		return "", err
	}
	return rel.Version, nil
}

// ApplyUpdate installs the latest release and waits for the outcome.
func (s *Server) ApplyUpdate() error {
	if _, err := s.startSelfUpdate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Minute)
	defer cancel()
	if j := s.waitJob(ctx, selfUpdateJob); j != nil && j.Err != "" {
		return errors.New(j.Err)
	}
	return nil
}
