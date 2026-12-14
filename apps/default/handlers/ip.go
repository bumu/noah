package handlers

import (
	"fmt"
	"net/http"
	"net/url"
	"noah/pkg/ipkit"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
	"github.com/ipipdotnet/ipdb-go"
)

type IpResponse struct {
	ClientIp  string      `json:"client_ip"`
	SearchIp  string      `json:"search_ip,omitempty"`
	UserAgent string      `json:"user_agent"`
	Headers   http.Header `json:"headers,omitempty"`
	Body      string      `json:"body,omitempty"`
	Method    string      `json:"method,omitempty"`
	Url       string      `json:"url,omitempty"`
	Args      url.Values  `json:"args,omitempty"`
	IpInfo    *IpInfo     `json:"ip_info,omitempty"`
}

type IpInfo struct {
	Country     string `json:"country,omitempty"`
	Region      string `json:"region,omitempty"`
	City        string `json:"city,omitempty"`
	District    string `json:"district,omitempty"`
	ISP         string `json:"isp,omitempty"`
	Owner       string `json:"owner,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
	Continent   string `json:"continent,omitempty"`
	ASN         string `json:"asn,omitempty"`
	IDC         string `json:"idc,omitempty"`
	Timezone    string `json:"timezone,omitempty"`
	Latitude    string `json:"latitude,omitempty"`
	Longitude   string `json:"longitude,omitempty"`
}

func toIpInfo(info *ipdb.CityInfo) *IpInfo {
	if info == nil {
		return nil
	}
	res := &IpInfo{
		Country:     info.CountryName,
		Region:      info.RegionName,
		City:        info.CityName,
		District:    info.DistrictName,
		ISP:         info.IspDomain,
		Owner:       info.OwnerDomain,
		CountryCode: info.CountryCode,
		Continent:   info.ContinentCode,
		ASN:         info.ASN,
		IDC:         info.IDC,
		Timezone:    info.Timezone,
		Latitude:    info.Latitude,
		Longitude:   info.Longitude,
	}
	if *res == (IpInfo{}) {
		return nil
	}
	return res
}

func lookupIpInfo(targetIP, lang string) *IpInfo {
	if targetIP == "" {
		return nil
	}
	info, err := ipkit.IpdbFindWithLanguage(targetIP, lang)
	if err != nil {
		return nil
	}
	return toIpInfo(info)
}

func (deps registerDeps) IpHandler(w http.ResponseWriter, r *http.Request) {
	// By default, remote address is the client ip.
	cip := ipkit.GetRealIP(r)

	// Use X-Real-Ip if it exists.
	xRealIp := r.Header.Get("X-Real-Ip")
	if xRealIp != "" {
		cip = xRealIp
	}

	// User direct access to the fly service.
	flyClientIp := r.Header.Get("Fly-Client-IP")
	if xRealIp == "" && flyClientIp != "" {
		cip = flyClientIp
	}

	if r.Header.Get("X-Debug") != "" {
		headers := r.Header
		w.Write([]byte(fmt.Sprintf("%s\n", headers)))
	}

	searchIp := chi.URLParam(r, "search_ip")
	if searchIp == "" {
		searchIp = cip
	}

	msg := &IpResponse{
		ClientIp: cip,
		Headers:  r.Header,
		IpInfo:   lookupIpInfo(searchIp, r.URL.Query().Get("lang")),
	}
	render.JSON(w, r, msg)
}

func (deps registerDeps) IpJsonHandler(w http.ResponseWriter, r *http.Request) {
	// By default, remote address is the client ip.
	cip := ipkit.GetRealIP(r)
	userAgent := r.Header.Get("User-Agent")
	searchIp := chi.URLParam(r, "ip")

	targetIP := searchIp
	if targetIP == "" {
		targetIP = cip
	}

	msg := &IpResponse{
		ClientIp:  cip,
		SearchIp:  searchIp,
		UserAgent: userAgent,
		IpInfo:    lookupIpInfo(targetIP, r.URL.Query().Get("lang")),
	}

	render.JSON(w, r, msg)
}
