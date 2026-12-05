// Command dikaricloud-sync synchronizes a Windows directory with a personal Drive.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (c *client) login(ctx context.Context, user, password string, secondFactor func() (string, error)) (string, error) {
	var res struct {
		RequiresTwoFactor bool
		Token             string
		User              struct{ ID string }
	}
	req := map[string]string{"identifier": user, "password": password}
	if err := c.json(ctx, "POST", "/auth/login", req, &res); err != nil {
		return "", err
	}
	if res.RequiresTwoFactor {
		code, err := secondFactor()
		if err != nil {
			return "", err
		}
		req["totpCode"] = code
		if err = c.json(ctx, "POST", "/auth/login", req, &res); err != nil {
			return "", err
		}
	}
	if res.User.ID == "" || res.Token == "" {
		return "", errors.New("login belum menghasilkan sesi")
	}
	c.token = res.Token
	return res.User.ID, nil
}

type console struct{ in *bufio.Reader }

func (p console) line(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	s, err := p.in.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(s, "\r\n"), nil
}
func (p console) secret(label string) (string, error) {
	h := windows.Handle(os.Stdin.Fd())
	var previous uint32
	if err := windows.GetConsoleMode(h, &previous); err != nil {
		return "", errors.New("jalankan dari terminal Windows interaktif untuk memasukkan kredensial")
	}
	if err := windows.SetConsoleMode(h, previous&^windows.ENABLE_ECHO_INPUT); err != nil {
		return "", err
	}
	defer windows.SetConsoleMode(h, previous)
	defer fmt.Fprintln(os.Stderr)
	return p.line(label)
}

var errUsage = errors.New("argumen tidak valid")

func foreground(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("dikaricloud-sync", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	server := fs.String("server", "", "URL server")
	dir := fs.String("dir", "", "folder lokal khusus")
	user := fs.String("user", "", "username atau email")
	remote := fs.String("remote", "", "ID folder Drive")
	interval := fs.Duration("interval", time.Minute, "jeda antar pemindaian")
	mode := fs.String("mode", "mirror", "mirror atau stream")
	cacheMiB := fs.Int64("cache-mib", defaultStreamCache>>20, "batas cache Stream dalam MiB")
	once := fs.Bool("once", false, "satu pemindaian")
	drive := fs.String("drive", "auto", "huruf drive Windows, auto, atau off")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printManual(os.Stdout, false)
			return nil
		}
		return fmt.Errorf("%w: %v. Gunakan --help", errUsage, err)
	}
	if fs.NArg() != 0 || *interval < 10*time.Second {
		return fmt.Errorf("%w: periksa opsi dan interval minimum 10s dengan --help", errUsage)
	}
	if *cacheMiB < 1 || *cacheMiB > 1<<30 {
		return fmt.Errorf("%w: masukkan batas cache 1 sampai 1073741824 MiB", errUsage)
	}
	if err := checkSyncOptions(*mode, *cacheMiB<<20); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if *mode == "stream" && *once {
		return fmt.Errorf("%w: mode stream memerlukan provider aktif", errUsage)
	}
	choice, err := driveChoice(*drive)
	if err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	prompt := console{bufio.NewReader(os.Stdin)}
	for _, input := range []struct {
		target *string
		label  string
	}{{server, "URL server: "}, {user, "Username atau email: "}, {dir, "Folder lokal khusus (NTFS): "}} {
		if *input.target == "" {
			*input.target, err = prompt.line(input.label)
			if err != nil {
				return err
			}
			*input.target = strings.TrimSpace(*input.target)
			if *input.target == "" {
				return errors.New("isian wajib kosong")
			}
		}
	}
	c, err := newClient(*server)
	if err != nil {
		return err
	}
	pass, err := prompt.secret("Password: ")
	if err != nil {
		return err
	}
	uid, err := c.login(ctx, *user, pass, func() (string, error) { return prompt.secret("Kode autentikasi dua faktor: ") })
	pass = ""
	if err != nil {
		return err
	}
	defer func() {
		logout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.json(logout, "POST", "/auth/logout", nil, nil)
	}()
	if *mode == "stream" {
		return runStream(ctx, c, *dir, uid, *remote, choice, *interval, *cacheMiB<<20)
	}
	return runConnected(ctx, c, *dir, uid, *remote, choice, *interval, *once)
}

func runConnected(ctx context.Context, c *client, dir, uid, remote, drive string, interval time.Duration, once bool) error {
	d, err := openDisk(dir)
	if err != nil {
		return err
	}
	defer d.close()
	s, err := d.load(c.base, uid, remote)
	if err != nil {
		return err
	}
	if err := d.recoverMirrorFiles(); err != nil {
		log.Printf("Pemulihan Mirror belum selesai: %v", err)
	}
	choice, err := driveChoice(drive)
	if err != nil {
		return err
	}
	location := d.r.Name()
	if !once && choice == "off" {
		if err := releaseRecordedDrive(location); err != nil {
			return err
		}
	}
	if !once && choice != "off" {
		m, err := mountDrive(location, choice)
		if err != nil && choice != "" {
			return err
		}
		if err != nil {
			log.Printf("Drive Windows belum terpasang: %v. Sinkronisasi berlanjut di %s", err, location)
		} else {
			defer func() {
				if err := m.close(); err != nil {
					log.Printf("Gagal melepas drive %s: %v", m.letter, err)
				}
			}()
			location = m.letter
			log.Printf("Drive terpasang di This PC (%s)", location)
		}
	}
	installedReady(ctx, location)
	log.Println("Sinkronisasi aktif.")
	delay := interval
	for ctx.Err() == nil {
		err = syncPass(ctx, c, d, s)
		if ctx.Err() != nil {
			return nil
		}
		if once || mirrorSyncTerminal(err) {
			return err
		}
		installedSyncResult(ctx, location, err)
		if err != nil {
			log.Printf("Pemindaian belum selesai: %v", err)
		}
		var networkErr net.Error
		var problem *apiError
		transient := errors.As(err, &networkErr) || (errors.As(err, &problem) && (problem.status == 429 || problem.status >= 500))
		if !transient {
			delay = interval
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
			if transient && delay < 15*time.Minute {
				delay = min(delay*2, 15*time.Minute)
			}
		}
	}
	return nil
}

// A console build preserves normal pipe and terminal behaviour for --help and
// foreground sync. Hide only a console Windows allocated for this one process.
func hideOwnConsole() {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	var pids [2]uint32
	n, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n == 1 && pids[0] == uint32(os.Getpid()) {
		h, _, _ := kernel.NewProc("GetConsoleWindow").Call()
		if h != 0 {
			windows.NewLazySystemDLL("user32.dll").NewProc("ShowWindow").Call(h, 0)
		}
		kernel.NewProc("FreeConsole").Call()
	}
}

func dispatch(ctx context.Context, args []string) error {
	if len(args) == 0 || (len(args) == 1 && args[0] == "setup") {
		hideOwnConsole()
		return graphicalSetup()
	}
	if len(args) == 1 {
		switch args[0] {
		case "--help", "-help", "-h", "help", "/?":
			printManual(os.Stdout, false)
			return nil
		case "--man", "man":
			printManual(os.Stdout, true)
			return nil
		case "agent":
			hideOwnConsole()
			return runInstalled(ctx)
		case "status":
			message, err := installedStatus()
			if err == nil {
				fmt.Println(message)
			}
			return err
		case "start":
			return startInstalled()
		case "stop":
			return stopInstalled()
		case "uninstall":
			return uninstallInstalled()
		}
	}
	if len(args) == 2 && args[0] == "play-explorer" {
		hideOwnConsole()
		if _, err := dispatchStreamFileAction(ctx, []string{"play", args[1]}); err != nil {
			setupAlert(0, err.Error(), windows.MB_ICONERROR)
			return err
		}
		return nil
	}
	if handled, err := dispatchStreamFileAction(ctx, args); handled {
		return err
	}
	return foreground(ctx, args)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := dispatch(ctx, os.Args[1:])
	stop()
	if err == nil {
		return
	}
	log.Print(err)
	if errors.Is(err, errUsage) {
		os.Exit(2)
	}
	os.Exit(1)
}
