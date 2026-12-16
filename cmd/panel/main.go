package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"mc-panel-backend/internal/api"
	"mc-panel-backend/internal/auth"
)

type diskConfig struct {
	ServerDir      string              `json:"server_dir"`
	Java           string              `json:"java"`
	Jar            string              `json:"jar"`
	JVMArgs        []string            `json:"jvm_args"`
	PasswordHash   string              `json:"password_hash"`
	Bind           string              `json:"bind"`
	Servers        []api.ServerProfile `json:"servers,omitempty"`
	ActiveServerID string              `json:"active_server_id,omitempty"`
	ServersRoot    string              `json:"servers_root,omitempty"`
}

func main() {
	setPassword := flag.Bool("set-password", false, "read a new panel password from stdin and save its password hash")
	flag.Parse()
	cfgPath := os.Getenv("MC_PANEL_CONFIG")
	if cfgPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			log.Fatal(err)
		}
		cfgPath = filepath.Join(home, ".config", "mc-panel", "config.json")
	}
	if *setPassword {
		if err := writePassword(cfgPath); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Panel password hash saved to %s\n", cfgPath)
		return
	}
	s, err := api.New(cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	addr := os.Getenv("MC_PANEL_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8787"
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") && addr != "localhost:8787" {
		log.Fatalf("unsafe bind %q: MC_PANEL_ADDR must use 127.0.0.1", addr)
	}
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, s.Handler()))
}
func writePassword(path string) error {
	r := bufio.NewReader(os.Stdin)
	pw, err := r.ReadString('\n')
	if err != nil && len(pw) == 0 {
		return fmt.Errorf("read password from stdin: %w", err)
	}
	pw = strings.TrimSuffix(strings.TrimSuffix(pw, "\n"), "\r")
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	c := diskConfig{}
	if b, e := os.ReadFile(path); e == nil {
		if e = json.Unmarshal(b, &c); e != nil {
			return fmt.Errorf("parse existing config: %w", e)
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if c.ServerDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("find user home directory: %w", err)
		}
		c.ServerDir = filepath.Join(home, "Desktop", "server")
	}
	if c.Java == "" {
		c.Java = "java"
	}
	if c.Jar == "" {
		c.Jar = "server.jar"
	}
	if len(c.JVMArgs) == 0 {
		c.JVMArgs = []string{"-Xms1G", "-Xmx2G", "-jar", c.Jar}
	}
	if c.Bind == "" {
		c.Bind = "127.0.0.1:8787"
	}
	c.PasswordHash = hash
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
