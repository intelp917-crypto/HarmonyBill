// keygen is the offline license key generator for HarmonyBill.
//
// Commands:
//
//	keygen init  --out keys
//	keygen issue --private keys/private.key --code XXXX-XXXX-XXXX --plan pro --name "Shop" [--exp 1405/12/29]
//	keygen inspect --public keys/public.key --license "HB1...."
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type payload struct {
	V    int       `json:"v"`
	Plan string    `json:"plan"`
	Name string    `json:"name"`
	Exp  string    `json:"exp"`
	H    [3]string `json:"h"`
	Iat  int64     `json:"iat"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}
	var err error
	switch os.Args[1] {
	case "init":
		err = cmdInit(os.Args[2:])
	case "issue":
		err = cmdIssue(os.Args[2:])
	case "inspect":
		err = cmdInspect(os.Args[2:])
	case "help", "-h", "--help":
		usage()
	default:
		err = fmt.Errorf("unknown command: %s", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`HarmonyBill key generator

  init    --out <dir>                 Generate a new Ed25519 key pair (private.key + public.key)
  issue   --private <file> --code <DEVICE-CODE> --plan <pro|enterprise> [--name <name>] [--exp <YYYY/MM/DD>]
  inspect --public <file> --license <key>

After "init", copy the content of public.key into backend/internal/app/public_key.txt
(or run the build script) and rebuild HarmonyBill. Keep private.key secret.
`)
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	out := fs.String("out", "keys", "output directory")
	_ = fs.Parse(args)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	privPath := filepath.Join(*out, "private.key")
	pubPath := filepath.Join(*out, "public.key")
	if _, err := os.Stat(privPath); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite your private key", privPath)
	}
	if err := os.WriteFile(privPath, []byte(hex.EncodeToString(priv.Seed())+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(pubPath, []byte(hex.EncodeToString(pub)+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Println("Key pair created:")
	fmt.Println("  private:", privPath, "(keep secret)")
	fmt.Println("  public :", pubPath)
	fmt.Println("Public key:", hex.EncodeToString(pub))
	return nil
}

func loadPrivateKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid private key file")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func loadPublicKey(path string) (ed25519.PublicKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("invalid public key file")
	}
	return ed25519.PublicKey(raw), nil
}

func encodeCode(s string) string {
	// normalize device code into three 8-char base32 chunks
	parts := strings.Split(strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", "")), "-")
	var out [3]string
	for i := 0; i < 3; i++ {
		if i < len(parts) {
			out[i] = parts[i]
		}
	}
	return out[0] + "-" + out[1] + "-" + out[2]
}

func parseDeviceCode(code string) ([3]string, error) {
	var h [3]string
	parts := strings.Split(strings.TrimSpace(code), "-")
	if len(parts) != 3 {
		return h, errors.New("device code must have 3 parts like AAAAAAAA-BBBBBBBB-CCCCCCCC")
	}
	for i := 0; i < 3; i++ {
		p := strings.ToUpper(parts[i])
		if len(p) != 8 {
			return h, fmt.Errorf("device code part %d must have 8 characters", i+1)
		}
		if _, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(p); err != nil {
			return h, fmt.Errorf("device code part %d is not valid base32", i+1)
		}
		h[i] = p
	}
	return h, nil
}

func cmdIssue(args []string) error {
	fs := flag.NewFlagSet("issue", flag.ExitOnError)
	privPath := fs.String("private", "keys/private.key", "private key file")
	code := fs.String("code", "", "device code (from the app's license screen)")
	plan := fs.String("plan", "pro", "plan: pro or enterprise")
	name := fs.String("name", "", "customer or shop name")
	exp := fs.String("exp", "", "expiry date YYYY/MM/DD in Jalali (empty = perpetual)")
	_ = fs.Parse(args)
	if strings.TrimSpace(*code) == "" {
		return errors.New("--code is required")
	}
	if *plan != "pro" && *plan != "enterprise" {
		return errors.New("--plan must be pro or enterprise")
	}
	expStr := strings.TrimSpace(*exp)
	if expStr != "" {
		if _, err := time.Parse("2006/01/02", expStr); err != nil {
			return errors.New("--exp must look like 1405/12/29")
		}
	}
	h, err := parseDeviceCode(*code)
	if err != nil {
		return err
	}
	priv, err := loadPrivateKey(*privPath)
	if err != nil {
		return err
	}
	p := payload{V: 1, Plan: *plan, Name: strings.TrimSpace(*name), Exp: expStr, H: h, Iat: time.Now().Unix()}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	sig := ed25519.Sign(priv, []byte(payloadB64))
	key := "HB1." + payloadB64 + "." + base64.RawURLEncoding.EncodeToString(sig)
	fmt.Println(key)
	return nil
}

func cmdInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ExitOnError)
	pubPath := fs.String("public", "keys/public.key", "public key file")
	lic := fs.String("license", "", "license key string")
	_ = fs.Parse(args)
	key := strings.TrimSpace(*lic)
	parts := strings.Split(key, ".")
	if len(parts) != 3 || parts[0] != "HB1" {
		return errors.New("invalid license format")
	}
	pub, err := loadPublicKey(*pubPath)
	if err != nil {
		return err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte(parts[1]), sig) {
		return errors.New("signature is not valid for this public key")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return err
	}
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	out, _ := json.MarshalIndent(p, "", "  ")
	fmt.Println(string(out))
	return nil
}
