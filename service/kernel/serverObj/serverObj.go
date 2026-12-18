package serverObj

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/v2rayA/v2rayA/conf"
	"github.com/v2rayA/v2rayA/kernel/coreObj"
	"github.com/v2rayA/v2rayA/kernel/v2ray/where"
)

var ErrInvalidParameter = fmt.Errorf("invalid parameters")
var ErrUnsupportedLinkType = fmt.Errorf("unsupported link type")

type ServerObj interface {
	Configuration(info PriorInfo) (c Configuration, err error)
	ExportToURL() string
	NeedPluginPort() bool
	ProtoToShow() string
	GetProtocol() string
	GetHostname() string
	GetPort() int
	GetName() string
	SetName(name string)
}

// NormalizeConnection removes display and share-format fields for identity
// comparisons. The caller must pass a private copy, never a stored node or a
// node used for generation. The exact preflight input still includes labels.
func NormalizeConnection(node ServerObj) {
	node.SetName("")
	if v, ok := node.(*V2Ray); ok {
		*v = v.WithConnectionDefaults()
		// V holds the original VLESS URI (including its fragment) or the
		// VMess share format version. Outbound generation uses parsed fields.
		v.V = ""
	}
}

type Configuration struct {
	CoreOutbound            coreObj.OutboundObject
	ExtraOutbounds          []coreObj.OutboundObject
	PluginChain             string // The first is a server plugin, and the others are client plugins. Split by ",".
	UDPSupport              bool
	PluginManagerServerLink string
}

type PriorInfo struct {
	Offline     bool // Static inspection must not contact NTP or run external plugins.
	Context     context.Context
	Variant     where.Variant
	CoreVersion string
	Tag         string
	PluginPort  int
	Backend     string // effective backend: "v2ray" or "" (daeuniverse/system default)
}

// BackendGetter is implemented by server types that support backend selection.
type BackendGetter interface {
	GetBackend() string
}

func (info *PriorInfo) PluginObj() coreObj.OutboundObject {
	return coreObj.OutboundObject{
		Tag:      info.Tag,
		Protocol: "socks",
		Settings: coreObj.Settings{
			Servers: []coreObj.Server{
				{
					Address: "127.0.0.1",
					Port:    info.PluginPort,
				},
			}},
	}
}

type FromLinkCreator func(link string) (ServerObj, error)
type EmptyCreator func() (ServerObj, error)

var fromLinkCreators = make(map[string]FromLinkCreator)
var emptyCreators = make(map[string]EmptyCreator)

func FromLinkRegister(name string, creator FromLinkCreator) {
	fromLinkCreators[name] = creator
}
func EmptyRegister(name string, creator EmptyCreator) {
	emptyCreators[name] = creator
}
func New(name string) (ServerObj, error) {
	if creator, ok := emptyCreators[name]; ok {
		return creator()
	} else if pm := conf.GetEnvironmentConfig().PluginManager; pm != "" {
		// we do not support to override build-in protocols
		creator := emptyCreators[PluginManagerScheme]
		return creator()
	} else {
		return nil, fmt.Errorf("%w: %v", ErrUnsupportedLinkType, name)
	}
}

// NewNativeFromLink only calls built-in parsers. A preview of untrusted
// text must not delegate unknown schemes to an installed plugin manager.
func NewNativeFromLink(name, link string) (ServerObj, error) {
	if creator, ok := fromLinkCreators[name]; ok && name != PluginManagerScheme {
		return creator(link)
	}
	return nil, ErrUnsupportedLinkType
}

func NewFromLink(name string, link string) (ServerObj, error) {
	return NewFromLinkContext(context.Background(), name, link)
}

func NewFromLinkContext(ctx context.Context, name, link string) (ServerObj, error) {
	if creator, ok := fromLinkCreators[name]; ok && name != PluginManagerScheme {
		return creator(link)
	}
	if name == PluginManagerScheme || conf.GetEnvironmentConfig().PluginManager != "" {
		return newPluginContext(ctx, link)
	}
	return nil, fmt.Errorf("%w: %v", ErrUnsupportedLinkType, name)
}

func setValue(values *url.Values, key string, value string) {
	if value == "" {
		return
	}
	values.Set(key, value)
}

func isQueryTruthy(v string) bool {
	return v == "1" || strings.EqualFold(v, "true")
}

func updateLinkFragment(link, name string) string {
	if link == "" {
		return ""
	}
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	u.Fragment = name
	return u.String()
}
