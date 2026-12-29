// SPDX-License-Identifier: GPL-3.0-or-later

//go:build e2e && linux

package e2e

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	image = "nginx:1.25-alpine"
	label = "kubewarp-e2e"
	// maxLife ends the container by itself if even the clean-up was killed.
	maxLife = "1800"
)

// nginxConf switches the answers of /<member>/… by files in mode/<member>/, so that tests
// can run at the same time and need no reload.
const nginxConf = `worker_processes 4;
pid /tmp/nginx.pid;
error_log /tmp/error.log;
events { worker_connections 1024; }
http {
  log_format short '$status $request_uri';
  access_log /tmp/access.log short;
  default_type text/plain;
  ssl_certificate_key /e2e/cert/key.pem;
  root /e2e/html;
  server {
    listen 8443 ssl;
    ssl_certificate /e2e/cert/good.pem;
    location ~ ^/(?<m>[a-z0-9-]+)/ {
      if (-f /e2e/mode/$m/401) { return 401; }
      if (-f /e2e/mode/$m/403) { return 403; }
      if (-f /e2e/mode/$m/404) { return 404; }
      if (-f /e2e/mode/$m/500) { return 500; }
      if (-f /e2e/mode/$m/http) { return 302 http://$http_host$request_uri; }
      if (-f /e2e/mode/$m/moved) { return 302 https://$http_host/moved$request_uri; }
      if (-f /e2e/mode/$m/slow) { set $limit_rate 30k; }
      if (-f /e2e/mode/$m/chunked) { rewrite ^(.*)$ /chunked$1 last; }
    }
    location ^~ /moved/ { alias /e2e/html/; }
    location ^~ /chunked/ {
      alias /e2e/html/;
      sub_filter_types *;
      sub_filter 'never in the list' '';
      limit_rate 30k;
    }
  }
  server {
    listen 8444 ssl;
    ssl_certificate /e2e/cert/other.pem;
  }
}
`

// server is the container that all tests share.
type server struct {
	name string
	dir  string // mounted as /e2e
	addr string // host:port with the good certificate
	alt  string // host:port with the certificate of setCert
	ca   *authority
	key  *ecdsa.PrivateKey
}

var (
	srv *server
	exe string // the built program
)

func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	// Docker's messages for people go to stderr.
	if out, err := exec.Command("docker", "image", "inspect", "--format={{.Id}}", image).CombinedOutput(); err != nil {
		fmt.Printf("SKIPPED: the end-to-end test needs Docker and the image %s (docker pull %s): %v %s\n", image, image, err, strings.TrimSpace(string(out)))
		return 0
	}
	dir, err := os.MkdirTemp("", "kubewarp-e2e-")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	name := os.Getenv("KUBEWARP_E2E_NAME") // mise run e2e removes that one in any case
	if !strings.HasPrefix(name, label+"-") {
		name = label + "-" + strings.ToLower(rand.Text()[:12])
	}
	s := &server{name: name, dir: dir}
	clean := sync.OnceFunc(func() {
		if out, err := exec.Command("docker", "rm", "--force", "--volumes", s.name).CombinedOutput(); err != nil && !strings.Contains(string(out), "No such container") {
			fmt.Printf("could not remove the container %s: %v %s\n", s.name, err, out)
		}
		_ = os.RemoveAll(dir)
	})
	defer clean()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-stop
		clean()
		os.Exit(130)
	}()
	exe = filepath.Join(dir, "kubewarp")
	if out, err := exec.Command("go", "build", "-o", exe, "../cmd/kubewarp").CombinedOutput(); err != nil {
		fmt.Printf("build: %v\n%s", err, out)
		return 1
	}
	if err := s.start(); err != nil {
		fmt.Println("server:", err)
		return 1
	}
	srv = s
	return m.Run()
}

func (s *server) start() error {
	var err error
	if s.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		return err
	}
	if s.ca, err = newAuthority("Test CA"); err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(s.key)
	if err != nil {
		return err
	}
	good, err := s.ca.issue(s.key, "127.0.0.1", time.Hour)
	if err != nil {
		return err
	}
	for _, d := range []string{"html", "mode", "cert"} {
		if err := os.MkdirAll(filepath.Join(s.dir, d), 0o755); err != nil {
			return err
		}
	}
	err = errors.Join(
		os.Chmod(s.dir, 0o755), // the workers of nginx are another user
		s.write("nginx.conf", []byte(nginxConf)),
		s.write("ca.pem", s.ca.pem),
		s.write("cert/key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		s.write("cert/good.pem", good),
		s.write("cert/other.pem", good),
	)
	if err != nil {
		return err
	}
	if _, err := docker("run", "--detach", "--rm", "--pull=never", "--name", s.name, "--label", label+"="+s.name,
		"--publish", "127.0.0.1::8443", "--publish", "127.0.0.1::8444", "--volume", s.dir+":/e2e:ro",
		"--entrypoint", "sleep", image, maxLife); err != nil {
		return err
	}
	for port, addr := range map[string]*string{"8443": &s.addr, "8444": &s.alt} {
		out, err := docker("port", s.name, port)
		if err != nil {
			return err
		}
		*addr = strings.TrimSpace(out)
		if !strings.HasPrefix(*addr, "127.0.0.1:") {
			return fmt.Errorf("published on %q", *addr)
		}
	}
	return s.nginx(true)
}

func docker(args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, stderr.String())
	}
	return string(out), nil
}

// nginx starts or stops nginx in the container, which goes on.
func (s *server) nginx(on bool, how ...string) error {
	args := []string{"exec", s.name, "nginx", "-c", "/e2e/nginx.conf"}
	if !on {
		args = append(args, "-s", "stop")
	}
	if _, err := docker(append(args, how...)...); err != nil {
		return err
	}
	return s.until(func() bool { _, err := s.serial(s.addr); return (err == nil) == on })
}

func (s *server) until(ok func() bool) error {
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			return errors.New("nginx does not do what it should")
		}
	}
	return nil
}

// serial returns the serial number of the certificate at addr.
func (s *server) serial(addr string) (string, error) {
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0].SerialNumber.String(), nil
}

// setCert makes the second port present the certificate.
func (s *server) setCert(t *testing.T, cert []byte) {
	t.Helper()
	b, _ := pem.Decode(cert)
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.write("cert/other.pem", cert); err != nil {
		t.Fatal(err)
	}
	if err := s.nginx(true, "-s", "reload"); err != nil {
		t.Fatal(err)
	}
	seen := 0 // the old workers may still take a connection or two
	if err := s.until(func() bool {
		if got, err := s.serial(s.alt); err != nil || got != c.SerialNumber.String() {
			seen = 0
		} else {
			seen++
		}
		return seen >= 10
	}); err != nil {
		t.Fatal(err)
	}
}

// write replaces a file in one step.
func (s *server) write(rel string, data []byte) error {
	file := filepath.Join(s.dir, rel)
	if err := os.WriteFile(file+".new", data, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

type authority struct {
	key  *ecdsa.PrivateKey
	cert *x509.Certificate
	pem  []byte
}

func newAuthority(name string) (*authority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(48 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return &authority{key, cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}, err
}

// issue returns a certificate for the IP address that ends after valid (negative: ended).
func (a *authority) issue(key *ecdsa.PrivateKey, ip string, valid time.Duration) ([]byte, error) {
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		return nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "lists.example.com"}, IPAddresses: []net.IP{net.ParseIP(ip)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		NotBefore:   time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(valid),
	}, a.cert, &key.PublicKey, a.key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), err
}
