package httpapi

import (
	"fmt"
	"net"
	"net/http"
	"strconv"

	"stargate/internal/store"
	"stargate/internal/webserver"
)

// WebControl is the running management listener (nil in the desktop client).
type WebControl interface {
	Status() webserver.Status
	Apply(port, httpPort int) error
}

type webView struct {
	Supported bool `json:"supported"`
	webserver.Status
}

func (s *Server) getWeb(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Web == nil {
		return webView{}, nil
	}
	return webView{Supported: true, Status: s.Web.Status()}, nil
}

// putWeb changes the management ports immediately (no "apply" needed).
func (s *Server) putWeb(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Web == nil {
		return nil, bad("当前运行方式不支持修改访问端口")
	}
	var in struct {
		Port     int `json:"port"`
		HTTPPort int `json:"http_port"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Port < 1 || in.Port > 65535 || in.HTTPPort < 0 || in.HTTPPort > 65535 {
		return nil, bad("端口应在 1-65535(HTTP 跳转填 0 表示关闭)")
	}
	if in.Port == in.HTTPPort {
		return nil, bad("两个端口不能相同")
	}
	var err error
	s.St.View(func(d *store.Data) {
		used := systemPorts(d.Settings)
		for p, what := range used {
			if what == webPortName || what == httpPortName {
				delete(used, p)
			}
		}
		for _, ib := range d.Inbounds {
			if ib.Enabled {
				used[ib.Port] = "入站「" + ib.Name + "」"
			}
		}
		for _, p := range []int{in.Port, in.HTTPPort} {
			if what, ok := used[p]; ok {
				err = bad(fmt.Sprintf("端口 %d 已被 %s 使用", p, what))
			}
		}
	})
	if err != nil {
		return nil, err
	}
	old := s.Web.Status()
	if err := s.Web.Apply(in.Port, in.HTTPPort); err != nil {
		return nil, bad(err.Error())
	}
	if err := s.St.Update(func(d *store.Data) error {
		host, _, err := net.SplitHostPort(d.Settings.WebListen)
		if err != nil {
			host = "0.0.0.0"
		}
		d.Settings.WebListen = net.JoinHostPort(host, strconv.Itoa(in.Port))
		hp := in.HTTPPort
		d.Settings.WebHTTPPort = &hp
		return nil
	}); err != nil {
		_ = s.Web.Apply(old.HTTPSPort, old.HTTPPort)
		return nil, err
	}
	return s.getWeb(w, r)
}
