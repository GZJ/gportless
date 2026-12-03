package protocol

import "time"

type Endpoint struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
	Version  string `json:"apiVersion"`
}
type Route struct {
	Scheme     string `json:"upstreamScheme,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	LAN        bool   `json:"lan,omitempty"`
	Hostname   string `json:"hostname"`
	Port       int    `json:"port"`
	Host       string `json:"host,omitempty"`
	Lifetime   string `json:"lifetime,omitempty"`
	TTL        int    `json:"ttlSeconds,omitempty"`
	Project    string `json:"project,omitempty"`
}
type Target struct {
	Scheme     string `json:"scheme,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
}
type Record struct {
	LAN      bool       `json:"lan,omitempty"`
	LANURL   string     `json:"lanUrl,omitempty"`
	Pending  bool       `json:"pending,omitempty"`
	ID       string     `json:"id"`
	Hostname string     `json:"hostname"`
	Upstream Target     `json:"upstream"`
	URL      string     `json:"publicUrl"`
	Lifetime string     `json:"lifetime"`
	TTL      int        `json:"ttlSeconds,omitempty"`
	Expires  *time.Time `json:"expiresAt"`
	Revision int        `json:"revision"`
	Project  string     `json:"project,omitempty"`
}
