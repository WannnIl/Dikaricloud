package middleware

import (
	"context"
	"net"
	"net/http"
	"strings"
)

type proxyCtxKey string

const (
	ctxKeyClientIP      proxyCtxKey = "client_ip"
	ctxKeyIsHTTPS       proxyCtxKey = "is_https"
	ctxKeyForwardedHost proxyCtxKey = "forwarded_host"
)

type TrustedProxyExtractor struct {
	nets []*net.IPNet
}

func NewTrustedProxyExtractor(cidrs []string) *TrustedProxyExtractor {
	nets := make([]*net.IPNet, 0, len(cidrs))
	for _, raw := range cidrs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "/") {
			ip := net.ParseIP(raw)
			if ip == nil {
				continue
			}
			bits := 128
			if ip.To4() != nil {
				bits = 32
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, ipNet, err := net.ParseCIDR(raw)
		if err == nil {
			nets = append(nets, ipNet)
		}
	}
	return &TrustedProxyExtractor{nets: nets}
}

func (tp *TrustedProxyExtractor) isTrusted(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, n := range tp.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (tp *TrustedProxyExtractor) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteHost := r.RemoteAddr
		if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			remoteHost = h
		}
		remoteIP := net.ParseIP(strings.TrimSpace(remoteHost))
		clientIP := remoteHost
		isHTTPS := r.TLS != nil
		ctx := r.Context()

		if tp.isTrusted(remoteIP) {
			host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
			if host != "" && !strings.Contains(host, ",") {
				ctx = context.WithValue(ctx, ctxKeyForwardedHost, host)
			}
			// Walk X-Forwarded-For from right to left to prevent client-injected XFF spoofing
			if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
				parts := strings.Split(xff, ",")
				picked := ""
				for i := len(parts) - 1; i >= 0; i-- {
					candidateStr := strings.TrimSpace(parts[i])
					candidateIP := net.ParseIP(candidateStr)
					if candidateIP == nil {
						continue
					}
					picked = candidateIP.String()
					if !tp.isTrusted(candidateIP) {
						break
					}
				}
				if picked != "" {
					clientIP = picked
				}
			} else if xrip := strings.TrimSpace(r.Header.Get("X-Real-IP")); xrip != "" {
				if parsed := net.ParseIP(xrip); parsed != nil {
					clientIP = parsed.String()
				}
			}

			if proto := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); proto != "" {
				firstProto, _, _ := strings.Cut(proto, ",")
				if strings.TrimSpace(firstProto) == "https" {
					isHTTPS = true
				}
			}
		}

		ctx = context.WithValue(ctx, ctxKeyClientIP, clientIP)
		ctx = context.WithValue(ctx, ctxKeyIsHTTPS, isHTTPS)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func ClientIP(r *http.Request) string {
	if v, ok := r.Context().Value(ctxKeyClientIP).(string); ok && v != "" {
		return v
	}
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func IsHTTPS(r *http.Request) bool {
	if v, ok := r.Context().Value(ctxKeyIsHTTPS).(bool); ok {
		return v
	}
	return r.TLS != nil
}
