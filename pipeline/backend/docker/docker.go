// Copyright 2022 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/containerd/errdefs"
	"github.com/docker/go-connections/tlsconfig"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/moby/moby/client/pkg/jsonmessage"
	"github.com/moby/term"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"

	backend_types "go.woodpecker-ci.org/woodpecker/v3/pipeline/backend/types"
	"go.woodpecker-ci.org/woodpecker/v3/shared/httputil"
	"go.woodpecker-ci.org/woodpecker/v3/shared/utils"
)

const (
	containerKillTimeout               = 5 // seconds
	volumeRetryWait      time.Duration = 1 * time.Second
	maxRetry             uint          = 3
)

type docker struct {
	client client.APIClient
	info   system.Info
	config config
	images imageStore // see image_digest.go

	attached  attachments   // see logs.go
	folders   folders       // see folder.go
	exitGrace time.Duration // zero: defaultExitGrace
}

const (
	EngineName          = "docker"
	networkDriverNAT    = "nat"
	networkDriverBridge = "bridge"
	volumeDriver        = "local"
)

// New returns a new Docker Backend.
func New() backend_types.Backend {
	return &docker{
		client: nil,
	}
}

func (e *docker) Name() string {
	return EngineName
}

func (e *docker) IsAvailable(ctx context.Context) bool {
	if c, ok := ctx.Value(backend_types.CliCommand).(*cli.Command); ok {
		if c.IsSet("backend-docker-host") {
			return true
		}
	}
	_, err := os.Stat("/var/run/docker.sock")
	return err == nil
}

func httpClientOfOpts(dockerCertPath string, verifyTLS bool) (*http.Client, error) {
	if dockerCertPath == "" {
		return nil, nil
	}

	options := tlsconfig.Options{
		CAFile:             filepath.Join(dockerCertPath, "ca.pem"),
		CertFile:           filepath.Join(dockerCertPath, "cert.pem"),
		KeyFile:            filepath.Join(dockerCertPath, "key.pem"),
		InsecureSkipVerify: !verifyTLS,
	}
	tlsConf, err := tlsconfig.Client(options)
	if err != nil {
		return nil, fmt.Errorf("could not create TLS config from docker backend certificates: %w", err)
	}

	// client.WithHost can only configure a plain *http.Transport, so it must not be wrapped.
	return &http.Client{
		Transport:     &http.Transport{TLSClientConfig: tlsConf},
		CheckRedirect: client.CheckRedirect,
	}, nil
}

func (e *docker) Flags() []cli.Flag {
	return Flags
}

// Load new client for Docker Backend using environment variables.
func (e *docker) Load(ctx context.Context) (*backend_types.BackendInfo, error) {
	c, ok := ctx.Value(backend_types.CliCommand).(*cli.Command)
	if !ok {
		return nil, backend_types.ErrNoCliContextFound
	}

	dockerClientOpts := []client.Opt{client.WithUserAgent(httputil.UserAgent("backend-docker"))}
	httpClient, err := httpClientOfOpts(c.String("backend-docker-cert"), c.Bool("backend-docker-tls-verify"))
	if err != nil {
		return nil, err
	}
	if httpClient != nil {
		dockerClientOpts = append(dockerClientOpts, client.WithHTTPClient(httpClient))
	}
	if dockerHost := c.String("backend-docker-host"); dockerHost != "" {
		dockerClientOpts = append(dockerClientOpts, client.WithHost(dockerHost))
	}
	if dockerAPIVersion := c.String("backend-docker-api-version"); dockerAPIVersion != "" {
		dockerClientOpts = append(dockerClientOpts, client.WithAPIVersion(dockerAPIVersion))
	}

	cl, err := client.New(dockerClientOpts...)
	if err != nil {
		return nil, err
	}
	e.client = cl

	info, err := cl.Info(ctx, client.InfoOptions{})
	if err != nil {
		return nil, err
	}

	e.info = info.Info
	e.images = e.imageStore(ctx)

	e.config, err = configFromCli(c)
	if err != nil {
		return nil, err
	}

	return &backend_types.BackendInfo{
		Platform: e.info.OSType + "/" + normalizeArchType(e.info.Architecture),
	}, nil
}

func (e *docker) SetupWorkflow(ctx context.Context, conf *backend_types.Config, taskUUID string) error {
	log.Trace().Str("taskUUID", taskUUID).Msg("create workflow environment")

	var err error
	if inFolders(conf) {
		err = e.giveFolders(ctx, conf)
	} else {
		_, err = e.client.VolumeCreate(ctx, client.VolumeCreateOptions{
			Name:   conf.Volume,
			Driver: volumeDriver,
			Labels: map[string]string{labelWorkspace: conf.Volume},
		})
	}
	if err != nil {
		return err
	}

	networkDriver := networkDriverBridge
	if e.info.OSType == "windows" {
		networkDriver = networkDriverNAT
	}
	_, err = e.client.NetworkCreate(ctx, conf.Network, client.NetworkCreateOptions{
		Driver:     networkDriver,
		EnableIPv6: &e.config.enableIPv6,
	})
	return err
}

func (e *docker) StartStep(ctx context.Context, step *backend_types.Step, taskUUID string) error {
	return e.startStep(ctx, step, taskUUID, nil)
}

// startStep creates the container of a step and starts it, with prepare, if there
// is one, done between.
func (e *docker) startStep(ctx context.Context, step *backend_types.Step, taskUUID string, prepare func() error) error {
	options, err := parseBackendOptions(step)
	if err != nil {
		log.Error().Err(err).Msg("could not parse backend options")
	}

	log.Trace().Str("taskUUID", taskUUID).Msgf("start step %s", step.Name)

	config, err := e.toConfig(step, options)
	if err != nil {
		return err
	}
	hostConfig, err := toHostConfig(step, &e.config)
	if err != nil {
		return err
	}
	containerName := toContainerName(step)

	// create pull options with encoded authorization credentials.
	pullOpts := client.ImagePullOptions{}
	if step.AuthConfig.Username != "" && step.AuthConfig.Password != "" {
		pullOpts.RegistryAuth, _ = encodeAuthToBase64(step.AuthConfig)
	}

	// automatically pull the latest version of the image if requested
	// by the process configuration.
	if step.Pull {
		responseBody, pErr := e.client.ImagePull(ctx, config.Image, pullOpts)
		if pErr == nil {
			// TODO(1936): show image pull progress in web-ui
			fd, isTerminal := term.GetFdInfo(os.Stdout)
			if err := jsonmessage.DisplayJSONMessagesStream(responseBody, os.Stdout, fd, isTerminal, nil); err != nil {
				log.Error().Err(err).Msg("DisplayJSONMessagesStream")
			}
			responseBody.Close()
		}
		// Fix "Show warning when fail to auth to docker registry"
		// (https://web.archive.org/web/20201023145804/https://github.com/drone/drone/issues/1917)
		if pErr != nil && step.AuthConfig.Password != "" {
			return pErr
		}
	}

	// add default volumes to the host configuration
	hostConfig.Binds = utils.DeduplicateStrings(append(hostConfig.Binds, e.config.volumes...))

	if err := e.makeFolder(ctx, step); err != nil {
		return err
	}

	err = e.createContainer(ctx, client.ContainerCreateOptions{
		Config:     config,
		HostConfig: hostConfig,
		Name:       containerName,
	})
	if errdefs.IsNotFound(err) {
		// automatically pull and try to re-create the image if the
		// failure is caused because the image does not exist.
		responseBody, pErr := e.client.ImagePull(ctx, config.Image, pullOpts)
		if pErr != nil {
			return pErr
		}
		// TODO(1936): show image pull progress in web-ui
		fd, isTerminal := term.GetFdInfo(os.Stdout)
		if err := jsonmessage.DisplayJSONMessagesStream(responseBody, os.Stdout, fd, isTerminal, nil); err != nil {
			log.Error().Err(err).Msg("DisplayJSONMessagesStream")
		}
		responseBody.Close()

		err = e.createContainer(ctx, client.ContainerCreateOptions{
			Config:     config,
			HostConfig: hostConfig,
			Name:       containerName,
		})
	}
	if err != nil {
		return err
	}

	if len(step.NetworkMode) == 0 {
		for _, net := range step.Networks {
			_, err = e.client.NetworkConnect(ctx, net.Name, client.NetworkConnectOptions{
				EndpointConfig: &network.EndpointSettings{
					Aliases: net.Aliases,
				},
				Container: containerName,
			})
			if err != nil {
				return err
			}
		}

		// join the container to an existing network
		if e.config.network != "" {
			_, err = e.client.NetworkConnect(ctx, e.config.network, client.NetworkConnectOptions{
				Container: containerName,
			})
			if err != nil {
				return err
			}
		}
	}

	if prepare != nil {
		if err := prepare(); err != nil {
			return err
		}
	}

	// attach before starting, so no output is missed (see logs.go)
	attach, err := e.client.ContainerAttach(ctx, containerName, client.ContainerAttachOptions{
		Stream: true,
		Stdout: true,
		Stderr: true,
	})
	if err != nil {
		return fmt.Errorf("could not attach to container '%s': %w", step.Name, err)
	}
	e.attached.put(step.UUID, attach)

	if _, err := e.client.ContainerStart(ctx, containerName, client.ContainerStartOptions{}); err != nil {
		e.attached.drop(step.UUID)
		return err
	}
	return nil
}

func (e *docker) WaitStep(ctx context.Context, step *backend_types.Step, taskUUID string) (*backend_types.State, error) {
	log := log.Logger.With().Str("taskUUID", taskUUID).Str("stepUUID", step.UUID).Logger()
	log.Trace().Msgf("wait for step %s", step.Name)

	containerName := toContainerName(step)

	wait := e.client.ContainerWait(ctx, containerName, client.ContainerWaitOptions{})
	select {
	case resp := <-wait.Result:
		log.Trace().Msgf("ContainerWait returned with resp: %v", resp)
		if resp.Error != nil {
			return nil, fmt.Errorf("ContainerWait error: %s", resp.Error.Message)
		}
	case err := <-wait.Error:
		log.Trace().Msgf("ContainerWait returned with err: %v", err)
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	info, err := e.client.ContainerInspect(ctx, containerName, client.ContainerInspectOptions{})
	if err != nil {
		return nil, err
	}

	exitCode := info.Container.State.ExitCode
	// Windows Docker may return 4294967295 (uint32 max, i.e. int32(-1)) for abnormal exits.
	if int64(exitCode) == int64(4294967295) { //nolint:mnd // because it is int(^uint32(0))
		exitCode = -1
	}

	state := &backend_types.State{
		Exited:    true,
		ExitCode:  exitCode,
		OOMKilled: info.Container.State.OOMKilled,
	}
	if step.Type == backend_types.StepTypeClone && exitCode == 0 {
		state.BuiltCommit = e.builtCommit(ctx, step)
	}
	return state, nil
}

func (e *docker) TailStep(ctx context.Context, step *backend_types.Step, taskUUID string) (io.ReadCloser, error) {
	log.Trace().Str("taskUUID", taskUUID).Msgf("tail logs of step %s", step.Name)

	containerName := toContainerName(step)
	if attach, ok := e.attached.take(step.UUID); ok {
		return mergeStreams(ctx, attach.Reader, attach.Close, func() bool { return e.stillRunning(ctx, containerName) }), nil
	}

	// Only a step this backend did not start, or one tailed twice, has no
	// attached stream. The log file it falls back to can skip output.
	log.Warn().Str("taskUUID", taskUUID).Msgf("step %s has no attached output stream: reading its log file, which may skip output", step.Name)
	logs, err := e.client.ContainerLogs(ctx, containerName, client.ContainerLogsOptions{
		Follow:     true,
		ShowStdout: true,
		ShowStderr: true,
		Details:    false,
		Timestamps: false,
	})
	if err != nil {
		return nil, err
	}
	return mergeStreams(ctx, logs, func() { _ = logs.Close() }, nil), nil
}

// StepRunning implements types.Backend.
func (e *docker) StepRunning(ctx context.Context, step *backend_types.Step, _ string) (bool, error) {
	info, err := e.client.ContainerInspect(ctx, toContainerName(step), client.ContainerInspectOptions{})
	if errdefs.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Container.State != nil && info.Container.State.Running, nil
}

// stillRunning reports whether the container keeps running for the exit grace
// after its output stream ended. A step canceled meanwhile does not count.
func (e *docker) stillRunning(ctx context.Context, containerName string) bool {
	grace := e.exitGrace
	if grace == 0 {
		grace = defaultExitGrace
	}
	waitCtx, cancel := context.WithTimeout(ctx, grace)
	defer cancel()
	wait := e.client.ContainerWait(waitCtx, containerName, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case <-wait.Result:
		return false
	case err := <-wait.Error:
		// the wait gave up: on its deadline, still running; on any other
		// error, unknown, so no note
		return ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded)
	case <-waitCtx.Done():
		return ctx.Err() == nil
	}
}

func (e *docker) DestroyStep(ctx context.Context, step *backend_types.Step, taskUUID string) error {
	if err := e.StopStep(ctx, step, taskUUID); err != nil {
		return err
	}

	// now we clean up files left
	if _, err := e.client.ContainerRemove(ctx, toContainerName(step), removeOpts); err != nil && !isErrContainerNotFoundOrNotRunning(err) {
		return fmt.Errorf("could not remove container '%s': %w", step.Name, err)
	}
	if err := e.removeHelper(ctx, step); err != nil {
		return err
	}
	if step.InputsDeclared {
		e.removeOwnFolder(ctx, step)
	}
	return nil
}

// StopStep implements snapshot.Backend.
func (e *docker) StopStep(ctx context.Context, step *backend_types.Step, taskUUID string) error {
	log.Trace().Str("taskUUID", taskUUID).Msgf("stop step %s", step.Name)

	containerName := toContainerName(step)
	var stopErr error

	// a step that failed before TailStep took its output stream
	e.attached.drop(step.UUID)

	// we first signal to the container to stop ...
	if _, err := e.client.ContainerStop(ctx, containerName, client.ContainerStopOptions{
		Timeout: new(int(e.config.stopTimeout)),
	}); err != nil && !isErrContainerNotFoundOrNotRunning(err) {
		// we do not return error yet as we try to kill it first
		stopErr = fmt.Errorf("could not stop container '%s': %w", step.Name, err)
	}

	// ... and if stop does not work just force kill it
	if _, err := e.client.ContainerKill(ctx, containerName, client.ContainerKillOptions{
		Signal: "9",
	}); err != nil && !isErrContainerNotFoundOrNotRunning(err) {
		return errors.Join(stopErr, fmt.Errorf("could not kill container '%s': %w", step.Name, err))
	}
	return nil
}

func (e *docker) DestroyWorkflow(ctx context.Context, conf *backend_types.Config, taskUUID string) error {
	log.Trace().Str("taskUUID", taskUUID).Msgf("delete workflow environment")
	errWG := errgroup.Group{}

	for _, stage := range conf.Stages {
		for _, step := range stage.Steps {
			errWG.Go(func() error {
				defer e.folders.of.Delete(step.UUID)
				var err error
				for _, s := range slices.Backward(step.WithAfter()) { // the step's removes the folder
					err = errors.Join(err, e.DestroyStep(ctx, s, taskUUID))
				}
				return err
			})
		}
	}

	if err := errWG.Wait(); err != nil {
		log.Error().Err(err).Msgf("could not destroy all containers")
	}

	if conf.Volume != "" {
		if inFolders(conf) {
			if err := e.removeFolder(ctx, sharedFolder(conf)); err != nil {
				log.Error().Err(err).Msgf("could not remove the folder '%s'", sharedFolder(conf))
			}
			_ = e.removeVolume(ctx, templateOf(conf)) // the folders left hold it
		}
		_ = e.removeVolume(ctx, conf.Volume)
	}

	if _, err := e.client.NetworkRemove(ctx, conf.Network, client.NetworkRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		log.Error().Err(err).Msgf("could not remove network '%s'", conf.Network)
	}
	return nil
}

// removeVolume removes the volume once no container uses it any more. That it could not is
// logged too.
func (e *docker) removeVolume(ctx context.Context, name string) error {
	_, err := backoff.Retry(ctx, func() (any, error) {
		_, err := e.client.VolumeRemove(ctx, name, client.VolumeRemoveOptions{
			Force: true,
		})
		if err != nil && !isErrVolumeInUse(err) {
			return nil, backoff.Permanent(err)
		}
		return nil, err
	}, backoff.WithMaxTries(maxRetry), backoff.WithBackOff(&backoff.ExponentialBackOff{
		InitialInterval: volumeRetryWait,
		Multiplier:      2, //nolint:mnd
	}))
	if err != nil {
		log.Error().Err(err).Msgf("could not remove volume '%s'", name)
	}
	return err
}

var removeOpts = client.ContainerRemoveOptions{
	RemoveVolumes: true,
	RemoveLinks:   false,
	Force:         false,
}

// normalizeArchType converts the arch type reported by docker info into
// the runtime.GOARCH format
// TODO: find out if we we need to convert other arch types too
func normalizeArchType(s string) string {
	switch s {
	case "x86_64":
		return "amd64"
	case "aarch64":
		return "arm64"
	default:
		return s
	}
}
