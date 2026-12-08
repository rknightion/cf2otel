package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	MetricCertificatePack    = gensemconv.CloudflareCertificatePackName
	MetricCertificateExpiry  = gensemconv.CloudflareCertificateExpiryName
	AttrCertificateZone      = string(gensemconv.CloudflareCertificateZoneKey)
	AttrCertificatePackID    = string(gensemconv.CloudflareCertificatePackIDKey)
	AttrCertificateType      = string(gensemconv.CloudflareCertificateTypeKey)
	AttrCertificateAuthority = string(gensemconv.CloudflareCertificateAuthorityKey)
	AttrCertificateStatus    = string(gensemconv.CloudflareCertificateStatusKey)
)
