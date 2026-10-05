package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"

	"aperture/internal/api"
	"aperture/internal/browser"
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

func ServeUntilSignal(service *Service) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("Open Aperture:", service.Server.LaunchURL(service.URL))
	<-ctx.Done()
	return service.Close()
}
