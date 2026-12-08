package semconv

import (
	gensemconv "github.com/rknightion/cf2otel/internal/telemetry/semconv"
)

const (
	CollectorNameAccessSeats = "access.seats"
	MetricAccessSeats        = gensemconv.CloudflareAccessSeatsName
	// AttrAccessSeatType is the bounded string enum access or gateway, never a user identity.
	AttrAccessSeatType           = string(gensemconv.CloudflareAccessSeatTypeKey)
	EventAccessLogin             = gensemconv.CloudflareAccessLoginEvent
	EventAccessSCIM              = gensemconv.CloudflareAccessScimUpdateEvent
	MetricAccessLogins           = gensemconv.CloudflareAccessLoginsName
	MetricAccessIdentityLogins   = gensemconv.CloudflareAccessIdentityLoginsName
	MetricAccessRequests         = gensemconv.CloudflareAccessRequestsName
	MetricAccessApps             = gensemconv.CloudflareAccessAppsName
	MetricAccessUsers            = gensemconv.CloudflareAccessUsersName
	AttrAccessUserEmail          = string(gensemconv.CloudflareAccessUserEmailKey)
	AttrAccessUserID             = string(gensemconv.CloudflareAccessUserIDKey)
	AttrAccessUserIPAddress      = string(gensemconv.CloudflareAccessUserIpAddressKey)
	AttrAccessIdentityInferred   = string(gensemconv.CloudflareAccessIdentityInferredKey)
	AttrAccessIdentityLoginRayID = string(gensemconv.CloudflareAccessIdentityLoginRayIDKey)
	AttrAccessRayID              = string(gensemconv.CloudflareAccessRayIDKey)
	AttrAccessApp                = string(gensemconv.CloudflareAccessAppKey)
	AttrAccessAppID              = string(gensemconv.CloudflareAccessAppIDKey)
	AttrAccessAppType            = string(gensemconv.CloudflareAccessAppTypeKey)
	AttrAccessConnection         = string(gensemconv.CloudflareAccessConnectionKey)
	AttrAccessHost               = string(gensemconv.CloudflareAccessHostKey)
	AttrAccessPath               = string(gensemconv.CloudflareAccessPathKey)
	AttrAccessAction             = string(gensemconv.CloudflareAccessActionKey)
	AttrAccessAllowed            = string(gensemconv.CloudflareAccessAllowedKey)
	AttrAccessCountry            = string(gensemconv.CloudflareAccessCountryKey)
	AttrAccessLoginType          = string(gensemconv.CloudflareAccessLoginTypeKey)
	AttrAccessIdentityProvider   = string(gensemconv.CloudflareAccessIdentityProviderKey)
	AttrAccessServiceToken       = string(gensemconv.CloudflareAccessServiceTokenKey) //nolint:gosec // Attribute name, not a credential.
	AttrAccessSCIMResourceType   = string(gensemconv.CloudflareAccessScimResourceTypeKey)
	AttrAccessSCIMMethod         = string(gensemconv.CloudflareAccessScimMethodKey)
	AttrAccessSCIMStatus         = string(gensemconv.CloudflareAccessScimStatusKey)
	AttrAccessSCIMIDPID          = string(gensemconv.CloudflareAccessScimIdpIDKey)
	AttrAccessSCIMResourceID     = string(gensemconv.CloudflareAccessScimResourceIDKey)
	AttrAccessSCIMUserEmail      = string(gensemconv.CloudflareAccessScimUserEmailKey)
)
