package config

import (
	"errors"
	"strconv"
	"time"
)

const (
	DefaultKubernetesQPS   float32 = 50
	DefaultKubernetesBurst         = 100

	EnvKubernetesMode       = "THINKPIXELAR_KUBERNETES_MODE"
	EnvKubernetesKubeconfig = "THINKPIXELAR_KUBERNETES_KUBECONFIG"
	EnvKubernetesContext    = "THINKPIXELAR_KUBERNETES_CONTEXT"
	EnvKubernetesNamespace  = "THINKPIXELAR_KUBERNETES_NAMESPACE"
	EnvKubernetesAPITimeout = "THINKPIXELAR_KUBERNETES_API_TIMEOUT"
	EnvKubernetesQPS        = "THINKPIXELAR_KUBERNETES_QPS"
	EnvKubernetesBurst      = "THINKPIXELAR_KUBERNETES_BURST"
)

// Kubernetes contains only trusted control-plane connection settings. It is
// loaded separately so the HTTP-only service does not require cluster access.
type Kubernetes struct {
	Mode       string
	Kubeconfig string
	Context    string
	Namespace  string
	APITimeout time.Duration
	QPS        float32
	Burst      int
}

// KubernetesConfig is the JSON-file representation of Kubernetes settings.
type KubernetesConfig struct {
	Mode       string   `json:"mode"`
	Kubeconfig string   `json:"kubeconfig,omitempty"`
	Context    string   `json:"context,omitempty"`
	Namespace  string   `json:"namespace"`
	APITimeout Duration `json:"api_timeout"`
	QPS        float32  `json:"qps"`
	Burst      int      `json:"burst"`
}

func defaultKubernetesConfig() KubernetesConfig {
	return KubernetesConfig{
		Mode:       "in-cluster",
		APITimeout: Duration(15 * time.Second),
		QPS:        DefaultKubernetesQPS,
		Burst:      DefaultKubernetesBurst,
	}
}

// ToKubernetes converts file configuration to the runtime Kubernetes struct.
func (c KubernetesConfig) ToKubernetes() Kubernetes {
	return Kubernetes{
		Mode:       c.Mode,
		Kubeconfig: c.Kubeconfig,
		Context:    c.Context,
		Namespace:  c.Namespace,
		APITimeout: c.APITimeout.Duration(),
		QPS:        c.QPS,
		Burst:      c.Burst,
	}
}

func applyKubernetesEnvironment(target **KubernetesConfig, lookup func(string) (string, bool)) error {
	envs := []string{
		EnvKubernetesMode, EnvKubernetesKubeconfig, EnvKubernetesContext,
		EnvKubernetesNamespace, EnvKubernetesAPITimeout, EnvKubernetesQPS, EnvKubernetesBurst,
	}
	hasEnv := false
	for _, name := range envs {
		if _, ok := lookup(name); ok {
			hasEnv = true
			break
		}
	}
	if *target == nil && !hasEnv {
		return nil
	}
	if *target == nil {
		defaults := defaultKubernetesConfig()
		*target = &defaults
	} else {
		if (*target).Mode == "" {
			(*target).Mode = "in-cluster"
		}
		if (*target).APITimeout == 0 {
			(*target).APITimeout = Duration(15 * time.Second)
		}
		if (*target).QPS == 0 {
			(*target).QPS = DefaultKubernetesQPS
		}
		if (*target).Burst == 0 {
			(*target).Burst = DefaultKubernetesBurst
		}
	}
	c := *target
	stringValue(lookup, EnvKubernetesMode, func(v string) { c.Mode = v })
	stringValue(lookup, EnvKubernetesKubeconfig, func(v string) { c.Kubeconfig = v })
	stringValue(lookup, EnvKubernetesContext, func(v string) { c.Context = v })
	stringValue(lookup, EnvKubernetesNamespace, func(v string) { c.Namespace = v })
	if v, ok := lookup(EnvKubernetesAPITimeout); ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			return errors.New("invalid Kubernetes API timeout")
		}
		c.APITimeout = Duration(d)
	}
	if v, ok := lookup(EnvKubernetesQPS); ok {
		parsed, err := strconv.ParseFloat(v, 32)
		if err != nil {
			return errors.New("invalid Kubernetes QPS")
		}
		c.QPS = float32(parsed)
	}
	if v, ok := lookup(EnvKubernetesBurst); ok {
		parsed, err := strconv.Atoi(v)
		if err != nil {
			return errors.New("invalid Kubernetes burst")
		}
		c.Burst = parsed
	}
	return nil
}

// LoadKubernetes deliberately requires an explicit development kubeconfig;
// neither mode silently falls back to another source of cluster credentials.
func LoadKubernetes(lookup func(string) (string, bool)) (Kubernetes, error) {
	defaults := defaultKubernetesConfig()
	cfg := &defaults
	if err := applyKubernetesEnvironment(&cfg, lookup); err != nil {
		return Kubernetes{}, err
	}
	k := cfg.ToKubernetes()
	return k, k.Validate()
}

func (c Kubernetes) Validate() error {
	if c.Mode != "in-cluster" && c.Mode != "development" {
		return errors.New("invalid Kubernetes configuration mode")
	}
	if c.Mode == "in-cluster" && (c.Kubeconfig != "" || c.Context != "") {
		return errors.New("in-cluster mode forbids kubeconfig overrides")
	}
	if c.Mode == "development" && c.Kubeconfig == "" {
		return errors.New("development mode requires an explicit kubeconfig")
	}
	if c.APITimeout <= 0 || c.APITimeout > time.Minute {
		return errors.New("kubernetes API timeout must be positive and at most one minute")
	}
	if c.QPS < 0 || c.QPS > 500 {
		return errors.New("kubernetes QPS must be between 1 and 500")
	}
	if c.Burst < 0 || c.Burst > 1000 {
		return errors.New("kubernetes burst must be between 1 and 1000")
	}
	if len(c.Namespace) == 0 || len(c.Namespace) > 63 {
		return errors.New("invalid Kubernetes namespace")
	}
	for i, ch := range c.Namespace {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' && i > 0 && i < len(c.Namespace)-1) {
			return errors.New("invalid Kubernetes namespace")
		}
	}
	return nil
}
