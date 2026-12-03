//go:build js && wasm

// The web version: the same server, compiled to WebAssembly and run inside
// the page. The page hands each /api/ request to booxGo.request instead of
// sending it over the network, and adb commands go to the tablet over
// WebUSB through the page's booxAdb bridge (web/web.js in the site build).
package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall/js"
)

var version = "dev"

const webHost = "web"

var errNoWifi = errors.New("Wi-Fi isn't available in the browser. Download the Boox Debloat app to connect over Wi-Fi.")

func main() {
	cats, err := loadCatalogs()
	if err != nil {
		js.Global().Get("console").Call("error", err.Error())
		return
	}
	var handler http.Handler
	js.Global().Set("booxGo", js.ValueOf(map[string]any{
		"version": version,
		// start("usb") or start("demo", "x6"): which tablet the page talks to.
		"start": js.FuncOf(func(_ js.Value, args []js.Value) any {
			mode, kind := args[0].String(), ""
			if len(args) > 1 {
				kind = args[1].String()
			}
			var be Backend = webBackend{adb: js.Global().Get("booxAdb")}
			demo := mode == "demo"
			if demo {
				b, ok := demoBackendFor(cats, kind)
				if !ok {
					b, _ = demoBackendFor(cats, "c69")
				}
				be = b
			}
			logs := newActivityLog()
			logs.add("Started boox-debloat %s in the browser", version)
			s := &Server{
				cats:    cats,
				be:      loggedBackend{Backend: be, log: logs},
				token:   webHost,
				host:    webHost,
				demo:    demo,
				version: version,
				log:     logs,
			}
			handler = s.routes()
			return nil
		}),
		// request(method, url, headers [[k, v]...], body Uint8Array|null)
		// resolves to {status, headers [[k, v]...], body Uint8Array}.
		"request": js.FuncOf(func(_ js.Value, args []js.Value) any {
			method, url, hdrs := args[0].String(), args[1].String(), args[2]
			var body []byte
			if b := args[3]; !b.IsNull() && !b.IsUndefined() {
				body = make([]byte, b.Get("length").Int())
				js.CopyBytesToGo(body, b)
			}
			h := handler
			return js.Global().Get("Promise").New(js.FuncOf(func(_ js.Value, p []js.Value) any {
				resolve := p[0]
				go func() {
					rec := httptest.NewRecorder()
					defer func() {
						if r := recover(); r != nil {
							rec = httptest.NewRecorder()
							writeErr(rec, http.StatusInternalServerError, fmt.Sprint("Something went wrong: ", r))
						}
						resolve.Invoke(toJSResponse(rec))
					}()
					if h == nil {
						writeErr(rec, http.StatusServiceUnavailable, "Not started yet.")
						return
					}
					req := httptest.NewRequest(method, url, bytes.NewReader(body))
					req.Host = webHost
					for i := 0; i < hdrs.Length(); i++ {
						kv := hdrs.Index(i)
						req.Header.Add(kv.Index(0).String(), kv.Index(1).String())
					}
					h.ServeHTTP(rec, req)
				}()
				return nil
			}))
		}),
	}))
	if ready := js.Global().Get("booxGoReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {}
}

func toJSResponse(rec *httptest.ResponseRecorder) map[string]any {
	var hdrs []any
	for k, vs := range rec.Header() {
		for _, v := range vs {
			hdrs = append(hdrs, []any{k, v})
		}
	}
	b := rec.Body.Bytes()
	out := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(out, b)
	return map[string]any{"status": rec.Code, "headers": hdrs, "body": out}
}

// await waits for a JS promise. Only call it off the JS event loop (inside
// a goroutine), as every request handler is.
func await(p js.Value) (js.Value, error) {
	type result struct {
		v   js.Value
		err error
	}
	ch := make(chan result, 1)
	ok := js.FuncOf(func(_ js.Value, a []js.Value) any {
		ch <- result{v: a[0]}
		return nil
	})
	fail := js.FuncOf(func(_ js.Value, a []js.Value) any {
		msg := "unknown error"
		if len(a) > 0 {
			if m := a[0].Get("message"); m.Type() == js.TypeString {
				msg = m.String()
			} else {
				msg = a[0].Call("toString").String()
			}
		}
		ch <- result{err: errors.New(msg)}
		return nil
	})
	defer ok.Release()
	defer fail.Release()
	p.Call("then", ok, fail)
	r := <-ch
	return r.v, r.err
}

// webBackend runs adb commands over WebUSB through the page's bridge.
type webBackend struct{ adb js.Value }

func (w webBackend) call(name string, args ...any) (js.Value, error) {
	return await(w.adb.Call(name, args...))
}

func (w webBackend) Available() bool { return true }

func (w webBackend) Devices() ([]DeviceEntry, error) {
	list := w.adb.Call("devices")
	var out []DeviceEntry
	for i := 0; i < list.Length(); i++ {
		d := list.Index(i)
		out = append(out, DeviceEntry{Serial: d.Get("serial").String(), State: d.Get("state").String()})
	}
	return out, nil
}

// Shell joins the arguments with spaces, as the adb program does.
func (w webBackend) Shell(serial string, args ...string) (string, error) {
	v, err := w.call("shell", strings.Join(args, " "))
	if err != nil {
		return "", err
	}
	out := strings.ReplaceAll(v.Get("out").String(), "\r", "")
	if code := v.Get("code").Int(); code != 0 {
		return out, fmt.Errorf("exit status %d", code)
	}
	return out, nil
}

func toJSBytes(b []byte) js.Value {
	a := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(a, b)
	return a
}

func (w webBackend) Push(serial, local, remote string) error {
	data, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	_, err = w.call("push", remote, toJSBytes(data))
	return err
}

// Pull copies a file, or a folder and everything in it, like adb pull.
func (w webBackend) Pull(serial, remote, local string) error {
	st, err := w.call("stat", remote)
	if err != nil {
		return err
	}
	if !st.Get("dir").Bool() {
		v, err := w.call("pull", remote)
		if err != nil {
			return err
		}
		b := make([]byte, v.Get("length").Int())
		js.CopyBytesToGo(b, v)
		return os.WriteFile(local, b, 0o644)
	}
	if err := os.MkdirAll(local, 0o755); err != nil {
		return err
	}
	list, err := w.call("list", remote)
	if err != nil {
		return err
	}
	for i := 0; i < list.Length(); i++ {
		name := list.Index(i).String()
		if err := w.Pull(serial, path.Join(remote, name), filepath.Join(local, name)); err != nil {
			return err
		}
	}
	return nil
}

func (w webBackend) Install(serial, apk string) (string, error) {
	data, err := os.ReadFile(apk)
	if err != nil {
		return "", err
	}
	v, err := w.call("install", toJSBytes(data))
	if err != nil {
		return "", err
	}
	out := strings.ReplaceAll(v.Get("out").String(), "\r", "")
	if v.Get("code").Int() != 0 || !strings.Contains(out, "Success") {
		return out, errors.New("install failed")
	}
	return out, nil
}

func (w webBackend) Reboot(serial string) error {
	_, err := w.call("reboot")
	return err
}

func (w webBackend) Pair(addr, code string) (string, error)        { return "", errNoWifi }
func (w webBackend) Connect(addr string) (string, error)           { return "", errNoWifi }
func (w webBackend) TCPIP(serial string, port int) (string, error) { return "", errNoWifi }
func (w webBackend) MdnsServices() (string, error)                 { return "", errNoWifi }
func (w webBackend) RestartServer() error                          { return errNoWifi }
