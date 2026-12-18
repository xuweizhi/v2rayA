package serverObj

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	jsoniter "github.com/json-iterator/go"
	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/pkg/util/log"
)

var ErrUnsupportedPlugin = fmt.Errorf("unsupported plugin")

const PluginManagerScheme = "plugin-manager"

const (
	pluginHelperTimeout = 20 * time.Second
	pluginOutputLimit   = 1 << 20
)

var ErrPluginOutputLimit = errors.New("plugin response exceeds size limit")

// PluginInterrupted distinguishes an incomplete helper run from rejection
// of an individual node. A partial list cannot safely replace a subscription.
func PluginInterrupted(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrPluginOutputLimit)
}

type pluginOutput struct {
	buf    bytes.Buffer
	cancel context.CancelCauseFunc
}

func (o *pluginOutput) Write(p []byte) (int, error) {
	if len(p) > pluginOutputLimit-o.buf.Len() {
		o.cancel(ErrPluginOutputLimit)
		return 0, ErrPluginOutputLimit
	}
	return o.buf.Write(p)
}

// Parse and configuration are short-lived helpers. The long-running plugin
// itself is owned by the core lifecycle and is not subject to this timeout.
func pluginHelper(parent context.Context, executable string, args ...string) ([]byte, error) {
	if parent == nil {
		parent = context.Background()
	}
	timeout, stop := context.WithTimeout(parent, pluginHelperTimeout)
	defer stop()
	ctx, cancel := context.WithCancelCause(timeout)
	defer cancel(nil)
	output := &pluginOutput{cancel: cancel}
	cmd := exec.CommandContext(ctx, executable, args...)
	configurePluginProcess(cmd)
	cmd.WaitDelay = time.Second
	// Diagnostics and command arguments can contain provider credentials.
	cmd.Stdout = output
	err := cmd.Run()
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	if err != nil {
		return nil, fmt.Errorf("plugin helper failed: %w", err)
	}
	return output.buf.Bytes(), nil
}

func init() {
	FromLinkRegister(PluginManagerScheme, NewPlugin)
	EmptyRegister(PluginManagerScheme, func() (ServerObj, error) {
		return new(Plugin), nil
	})
}

type Plugin struct {
	Name           string `json:"pm_name"`
	Host           string `json:"pm_add"`
	Port           string `json:"pm_port"`
	ProtocolToShow string `json:"pm_protocol"`
	Link           string `json:"pm_link"`

	Protocol string `json:"protocol"`
}

func NewPlugin(link string) (ServerObj, error) {
	return newPluginContext(context.Background(), link)
}

func newPluginContext(ctx context.Context, link string) (ServerObj, error) {
	if pm := conf.GetEnvironmentConfig().PluginManager; pm != "" {
		b, err := pluginHelper(ctx, pm,
			"--stage=parse",
			fmt.Sprintf("--link=%v", link),
			fmt.Sprintf("--v2raya-confdir=%v", conf.GetEnvironmentConfig().Config),
		)
		if err != nil {
			return nil, err
		}
		const nExpected = 4
		fields := strings.SplitN(strings.TrimSpace(string(b)), ";", nExpected)
		if len(fields) < nExpected {
			return nil, fmt.Errorf("[PluginManager] expected %d fields in parse response", nExpected)
		}
		return &Plugin{
			Name:           fields[0],
			Host:           fields[1],
			Port:           fields[2],
			ProtocolToShow: fields[3],
			Link:           link,
			Protocol:       PluginManagerScheme,
		}, nil
	}
	return nil, ErrUnsupportedPlugin
}

func (v *Plugin) Configuration(info PriorInfo) (c Configuration, err error) {
	if info.Offline {
		return Configuration{}, ErrUnsupportedPlugin
	}
	if info.PluginPort <= 0 {
		return Configuration{}, fmt.Errorf("[PluginManager] invalid plugin port: %d", info.PluginPort)
	}
	if pm := conf.GetEnvironmentConfig().PluginManager; pm != "" {
		b, err := pluginHelper(info.Context, pm,
			"--stage=configuration",
			fmt.Sprintf("--link=%v", v.Link),
			fmt.Sprintf("--port=%v", info.PluginPort),
			fmt.Sprintf("--v2raya-confdir=%v", conf.GetEnvironmentConfig().Config),
		)
		if err != nil {
			return Configuration{}, fmt.Errorf("plugin configuration: %w", err)
		}
		var core coreObj.OutboundObject
		if err := jsoniter.Unmarshal(b, &core); err != nil {
			return Configuration{}, fmt.Errorf("[PluginManager] Error when Configuration: failed to parse json output")
		}
		core.Tag = info.Tag
		return Configuration{
			CoreOutbound:            core,
			PluginChain:             "",
			UDPSupport:              true,
			PluginManagerServerLink: v.Link,
		}, nil
	} else {
		return Configuration{}, ErrUnsupportedPlugin
	}
}

func (v *Plugin) ExportToURL() string {
	if v.Link == "" {
		log.Warn("You may need to re-import the node for PluginManager to take effect")
		return ""
	}
	return updateLinkFragment(v.Link, v.Name)
}

func (v *Plugin) NeedPluginPort() bool {
	return true
}

func (v *Plugin) ProtoToShow() string {
	return v.ProtocolToShow + "(plugin)"
}

func (v *Plugin) GetProtocol() string {
	return v.ProtocolToShow
}

func (v *Plugin) GetHostname() string {
	return v.Host
}

func (v *Plugin) GetPort() int {
	p, _ := strconv.Atoi(v.Port)
	return p
}

func (v *Plugin) GetName() string {
	return v.Name
}

func (v *Plugin) SetName(name string) {
	v.Name = name
	v.Link = updateLinkFragment(v.Link, name)
}
