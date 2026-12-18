package usecase

import (
	"slices"
	"strings"

	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/model"
	"github.com/Cepat-Kilat-Teknologi/snmp-olt-zte/v3/internal/utils"
)

// Filter the raw ZTE value before the offset turns a sentinel into a
// plausible reading. Keep the general conversion helper purely arithmetic.
func nativePower(raw any) (string, error) {
	switch raw {
	case -1, 0, 65535, -4000:
		return "N/A", nil
	}
	return utils.ConvertAndMultiply(raw)
}

func defaultField(v *string, fallback string) {
	if strings.TrimSpace(*v) == "" {
		*v = fallback
	}
}

func normalizePower(status string, values ...*string) {
	offline := false
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "offline", "los", "dying gasp", "dyinggasp", "poweroff":
		offline = true
	}
	for _, p := range values {
		if offline {
			*p = "N/A"
			continue
		}
		switch strings.ToLower(strings.TrimSpace(*p)) {
		case "", "na", "n/a", "0", "65535", "-4000", "-1":
			*p = "N/A"
		}
	}
}

// Some agents retain the last online power while the ONU is offline.
// Never mutate a shared singleflight result or the driver's backing slice.
func normalizeONUList(rows []model.ONUInfoPerBoard) []model.ONUInfoPerBoard {
	copied := false
	for i, row := range rows {
		defaultField(&row.Name, "Unknown")
		defaultField(&row.OnuType, "Unknown")
		defaultField(&row.SerialNumber, "Unknown")
		defaultField(&row.Status, "Unknown")
		normalizePower(row.Status, &row.RXPower)
		if row != rows[i] {
			if !copied {
				rows = slices.Clone(rows)
				copied = true
			}
			rows[i] = row
		}
	}
	return rows
}

func normalizeONUDetail(row model.ONUCustomerInfo) model.ONUCustomerInfo {
	if row.Board == 0 && row.PON == 0 && row.ID == 0 {
		return row
	}
	for _, v := range []*string{&row.Name, &row.OnuType, &row.SerialNumber, &row.Status} {
		defaultField(v, "Unknown")
	}
	for _, v := range []*string{&row.Description, &row.LastOnline, &row.LastOffline, &row.LastOfflineReason, &row.Uptime, &row.LastDownTimeDuration, &row.GponOpticalDistance} {
		defaultField(v, "N/A")
	}
	defaultField(&row.IPAddress, "0.0.0.0")
	normalizePower(row.Status, &row.RXPower, &row.TXPower)
	return row
}
