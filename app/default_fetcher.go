package app

import (
	"context"
	"errors"

	apperrors "github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/errors"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/trap"
)

// errNoDefaultOLT is returned when the registry has no default OLT to serve a
// trap or power-monitor lookup.
var errNoDefaultOLT = errors.New("no default OLT registered")

// defaultOLTFetcher implements the trap package's ONUDetailFetcher and
// ONUListFetcher by resolving the registry's default OLT on every call. The
// trap handler, batcher and power monitor live for the whole process, so
// capturing the default usecase once at startup would leave them bound to a
// closed SNMP pool after Reconcile rebuilds the default OLT.
type defaultOLTFetcher struct {
	reg     *OLTRegistry
	sources *trap.SourceAllowlist
}

func (f defaultOLTFetcher) GetByBoardIDAndPonID(ctx context.Context, boardID, ponID int) ([]model.ONUInfoPerBoard, error) {
	e, ok := f.reg.GetDefault()
	if !ok {
		return nil, errNoDefaultOLT
	}
	return e.UC.GetByBoardIDAndPonID(ctx, boardID, ponID)
}

func (f defaultOLTFetcher) GetByBoardIDPonIDAndOnuID(ctx context.Context, boardID, ponID, onuID int) (model.ONUCustomerInfo, error) {
	e, ok := f.reg.GetDefault()
	if !ok {
		return model.ONUCustomerInfo{}, errNoDefaultOLT
	}
	return e.UC.GetByBoardIDPonIDAndOnuID(ctx, boardID, ponID, onuID)
}

func (f defaultOLTFetcher) InvalidateONUCache(ctx context.Context, boardID, ponID, onuID int) error {
	e, ok := f.reg.GetDefault()
	if !ok {
		return errNoDefaultOLT
	}
	return e.UC.InvalidateONUCache(ctx, boardID, ponID, onuID)
}

// ForSource routes a trap to the OLT that sent it. With several OLTs
// registered, an unmatched source must not fall back to the default OLT:
// that would verify the ONU against the wrong device. A single-OLT
// deployment keeps the fallback because the trap source may be NAT-ed.
func (f defaultOLTFetcher) ForSource(source string) trap.ONUDetailFetcher {
	if f.sources != nil {
		var match *OLTEntry
		for _, id := range f.reg.List() {
			e, ok := f.reg.Get(id)
			if !ok || !f.sources.MatchesHost(e.OLT.Host, source) {
				continue
			}
			if match != nil {
				return unknownSourceFetcher{}
			}
			match = e
		}
		if match != nil && match.UC != nil {
			return match.UC
		}
	} else if e, ok := f.reg.GetByHost(source); ok && e.UC != nil {
		return e.UC
	}
	if f.reg.Len() > 1 {
		return unknownSourceFetcher{}
	}
	return f
}

// errUnknownTrapSource is a config-type error, which the batcher does not
// queue for retry.
var errUnknownTrapSource = apperrors.NewConfigError("trap source does not match a registered OLT", nil)

// unknownSourceFetcher fails every lookup so the trap handler skips
// verification instead of reading another OLT.
type unknownSourceFetcher struct{}

func (unknownSourceFetcher) GetByBoardIDAndPonID(context.Context, int, int) ([]model.ONUInfoPerBoard, error) {
	return nil, errUnknownTrapSource
}

func (unknownSourceFetcher) GetByBoardIDPonIDAndOnuID(context.Context, int, int, int) (model.ONUCustomerInfo, error) {
	return model.ONUCustomerInfo{}, errUnknownTrapSource
}

func (unknownSourceFetcher) InvalidateONUCache(context.Context, int, int, int) error {
	return errUnknownTrapSource
}
