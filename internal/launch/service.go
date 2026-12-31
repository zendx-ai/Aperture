package launch

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"aperture/internal/api"
	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type Service struct {
	Server    *api.Server
	Workspace *workspace.Workspace
	URL       string
	closeOnce sync.Once
	closeErr  error
}

func NewService(options api.Options) (*Service, error) {
	if options.UISecret == "" {
		options.UISecret = os.Getenv("APERTURE_UI_SECRET")
	}
	runtime := browser.New(options.DataDir)
	ws, err := workspace.New(options.DataDir, runtime)
	if err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	server, err := api.New(ws, options)
	if err != nil {
		return nil, errors.Join(err, ws.Close())
	}
	return &Service{Server: server, Workspace: ws}, nil
}

func (service *Service) Close() error {
	service.closeOnce.Do(func() {
		acceptErr := service.Server.StopAccepting()
		workspaceErr := service.Workspace.Close()
		serverErr := service.Server.Close()
		service.closeErr = errors.Join(acceptErr, workspaceErr, serverErr)
	})
	return service.closeErr
}

func Port() (int, error) {
	port := 4318
	if value := os.Getenv("APERTURE_PORT"); value != "" {
		var err error
		port, err = strconv.Atoi(value)
		if err != nil {
			return 0, fmt.Errorf("invalid APERTURE_PORT: %q", value)
		}
	}
	if port < 0 || port > 65535 {
		return 0, fmt.Errorf("invalid port: %d", port)
	}
	return port, nil
}

func Start(options api.Options, port int) (*Service, error) {
	service, err := NewService(options)
	if err != nil {
		return nil, err
	}
	service.URL, err = service.Server.Listen(fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, errors.Join(err, service.Close())
	}
	return service, nil
}

// Serve validates all arguments before opening storage in either executable.
func Serve(args []string, options api.Options) error {
	port, err := Port()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	linkFile := flags.String("link-file", "", "write the private launch link to this file instead of printing it")
	parentPipe := flags.Bool("exit-on-stdin-close", false, "close the workspace when the desktop parent closes stdin")
	flags.StringVar(&options.DataDir, "data-dir", options.DataDir, "private workspace data directory")
	flags.IntVar(&port, "port", port, "localhost service port")
	flags.StringVar(&options.AssetDir, "asset-dir", options.AssetDir, "built UI directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument to serve")
	}
	if port < 0 || port > 65535 {
		return fmt.Errorf("invalid port: %d", port)
	}
	if strings.TrimSpace(options.DataDir) == "" {
		return errors.New("serve requires a non-empty data directory")
	}
	options.DataDir, err = filepath.Abs(options.DataDir)
	if err != nil {
		return err
	}
	service, err := Start(options, port)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	link := service.Server.LaunchURL(service.URL)
	if *linkFile != "" {
		// A service's output goes to a log that other accounts may read.
		if err := domain.WritePrivateFile(*linkFile, []byte(link+"\n")); err != nil {
			return errors.Join(err, service.Close())
		}
		defer os.Remove(*linkFile)
		link = service.URL + " (private launch link saved)"
	}
	if _, err := fmt.Println("Open Aperture:", link); err != nil {
		return errors.Join(err, service.Close())
	}
	if *parentPipe {
		// The Windows shell owns the write end of this anonymous pipe. EOF
		// covers a normal window close as well as an unexpected parent exit.
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}
	<-ctx.Done()
	return service.Close()
}
