package ctxkey

// PrivacyProtected marks authenticated gateway processing, including all
// outbound attempts. It is never derived from a client header or body field.
const PrivacyProtected Key = "sub2redact.protected"
