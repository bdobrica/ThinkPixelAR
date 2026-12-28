package sessionruntimes

import (
	"encoding/json"

	"github.com/bdobrica/ThinkPixelAR/internal/config/runtimeprofiles"
	"github.com/bdobrica/ThinkPixelAR/internal/domain/runtimeprofile"
)

// LocalApproval records one operator-reviewed runtime/profile pair and its
// implementation evidence. It is read only from trusted process configuration.
type LocalApproval struct {
	RuntimeID           string          `json:"runtime_id"`
	AgentID             string          `json:"agent_id"`
	AgentVersionID      string          `json:"agent_version_id"`
	Manifest            json.RawMessage `json:"manifest"`
	ManifestDigest      string          `json:"manifest_digest"`
	Profile             json.RawMessage `json:"profile"`
	ProfileDigest       string          `json:"profile_digest"`
	Implementation      json.RawMessage `json:"implementation"`
	QualificationDigest string          `json:"qualification_digest"`
	PolicyDigest        string          `json:"policy_digest"`
}

// Catalog verifies the pinned documents and associates the external approval
// evidence with this pair. It performs no live compute qualification.
func (a LocalApproval) Catalog() (*Catalog, error) {
	profiles, err := a.Registry()
	if err != nil {
		return nil, err
	}
	approved := Approved{
		ID: a.RuntimeID, AgentID: a.AgentID, AgentVersionID: a.AgentVersionID,
		Digest: a.ManifestDigest, Manifest: a.Manifest, PolicyDigest: a.PolicyDigest,
	}
	return NewLocal([]Approved{approved}, profiles, func(_ json.RawMessage, p runtimeprofile.Profile) (json.RawMessage, error) {
		_, _, profileDigest, _, implementationDigest, ok := profiles.Lookup(p.Name)
		if !ok || profileDigest != a.ProfileDigest {
			return nil, ErrInvalid
		}
		return json.Marshal(map[string]string{
			"source": "operator-local-session-config", "qualification_digest": a.QualificationDigest,
			"runtime_digest": a.ManifestDigest, "profile_digest": profileDigest, "implementation_digest": implementationDigest,
		})
	})
}

// Registry resolves the same approved profile for LocalAuthority and the worker.
func (a LocalApproval) Registry() (*runtimeprofiles.Registry, error) {
	if !digest.MatchString(a.ProfileDigest) || !digest.MatchString(a.QualificationDigest) {
		return nil, ErrInvalid
	}
	var implementation struct {
		References runtimeprofile.Implementation `json:"references"`
	}
	if json.Unmarshal(a.Implementation, &implementation) != nil {
		return nil, ErrInvalid
	}
	profiles, err := runtimeprofiles.New()
	if err != nil {
		return nil, ErrInvalid
	}
	if err := profiles.Reload([][]byte{a.Profile}, func(p runtimeprofile.Profile) ([]byte, error) {
		if implementation.References != p.Implementation {
			return nil, ErrInvalid
		}
		return a.Implementation, nil
	}); err != nil {
		return nil, ErrInvalid
	}
	return profiles, nil
}
