package console

import (
	"context"
	"errors"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"

	"still-wanna-dance/internal/catalogmeta"
	"still-wanna-dance/internal/desktop"
)

func diagnosticListeners(t diagnosticTargets) (any, error) {
	endpoints := map[string]netip.AddrPort{"webUI": t.webUI}
	for name, ep := range map[string]netip.AddrPort{"http": t.http, "https": t.https} {
		if ep.IsValid() {
			endpoints[name] = ep
			continue
		}
		port := t.httpPort
		if name == "https" {
			port = t.httpsPort
		}
		if port > 0 && port <= 65535 {
			for _, ip := range []string{gatewayIP, legacyGatewayIP} {
				endpoints[name+"@"+ip] = netip.AddrPortFrom(netip.MustParseAddr(ip), uint16(port))
			}
		}
	}
	return desktop.LocalTCP4(endpoints)
}

func addressClass(ip netip.Addr) string {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid():
		return "unknown"
	case ip.IsUnspecified():
		return "unspecified"
	case ip.String() == gatewayIP:
		return "gateway"
	case ip.String() == legacyGatewayIP:
		return "legacy"
	case ip.IsLoopback():
		return "loopback"
	case ip.IsPrivate():
		return "private"
	case ip.IsLinkLocalUnicast():
		return "linkLocal"
	default:
		return "other"
	}
}

func diagnosticAddress(ip netip.Addr) diagnosticFields {
	family := 6
	if ip.Is4() {
		family = 4
	}
	return diagnosticFields{"family": family, "class": addressClass(ip)}
}

// Interface indices are local lookup keys only. Reuse the anonymous number
// across adapter, route, cache and best-interface rows in this one export.
type diagnosticInterfaces struct {
	numbers map[uint32]int
	errs    []error
}

func (ids *diagnosticInterfaces) id(index uint32) int {
	if index == 0 {
		return 0
	}
	if ids.numbers[index] == 0 {
		ids.numbers[index] = len(ids.numbers) + 1
	}
	return ids.numbers[index]
}

// Keep the other observations in the row. A failed hardware lookup in
// particular must not be mistaken for a virtual adapter.
func (ids *diagnosticInterfaces) fieldError(row diagnosticFields, field string, err error) {
	ids.errs = append(ids.errs, row.fieldError(field, err))
}

func (ids *diagnosticInterfaces) target(ip netip.Addr) diagnosticFields {
	var dst windows.Sockaddr
	if ip.Is4() {
		dst = &windows.SockaddrInet4{Addr: ip.As4()}
	} else {
		dst = &windows.SockaddrInet6{Addr: ip.As16()}
	}
	row := diagnosticAddress(ip)
	var index uint32
	if err := windows.GetBestInterfaceEx(dst, &index); err == nil {
		row["interface"] = ids.id(index)
	} else {
		ids.fieldError(row, "interface", err)
	}
	return row
}

func diagnosticNetwork(ctx context.Context, t diagnosticTargets) (any, error) {
	ids := diagnosticInterfaces{numbers: make(map[uint32]int)}
	data := diagnosticFields{}
	// Identify the incomplete sub-source without exporting system error text.
	store := func(key string, rows []diagnosticFields, err error) {
		data[key] = rows
		if err != nil {
			ids.errs = append(ids.errs, err)
			data[key+"Incomplete"] = true
			data[key+"ErrorCode"] = diagnosticErrorCode(err)
		}
	}
	adapters, err := ids.adapters()
	store("adapters", adapters, err)
	routes, err := ids.routes()
	store("routes", routes, err)
	for name, qtype := range map[string]uint16{"cachedA": windows.DNS_TYPE_A, "cachedAAAA": windows.DNS_TYPE_AAAA} {
		rows, err := ids.cachedDNS(qtype)
		store(name, rows, err)
	}
	if t.http.IsValid() {
		data["gateway"] = ids.target(t.http.Addr())
	}
	if t.proxy.IsValid() {
		data["proxy"] = ids.target(t.proxy)
	}
	seen := map[netip.Addr]bool{}
	downloads := []diagnosticFields{}
	for _, row := range t.routes.Snapshot() {
		if ctx.Err() != nil {
			return data, ctx.Err()
		}
		ip, err := netip.ParseAddr(row.IP)
		if err != nil || seen[ip] {
			continue
		}
		if len(downloads) == 16 {
			ids.errs = append(ids.errs, errDiagnosticTruncated)
			data["downloadTargetsIncomplete"] = true
			break
		}
		seen[ip] = true
		target := ids.target(ip)
		target["observedAt"] = row.ObservedAt
		target["failed"] = row.Failed
		downloads = append(downloads, target)
	}
	data["downloadTargets"] = downloads
	return data, errors.Join(ids.errs...)
}

func (ids *diagnosticInterfaces) adapters() ([]diagnosticFields, error) {
	size := uint32(15 << 10)
	var first *windows.IpAdapterAddresses
	for {
		if size < uint32(unsafe.Sizeof(*first)) || size > 4<<20 {
			return nil, errDiagnosticTruncated
		}
		buf := make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST|windows.GAA_FLAG_SKIP_FRIENDLY_NAME, 0, first, &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW || size <= uint32(len(buf)) {
			return nil, err
		}
	}
	rows := []diagnosticFields{}
	for a := first; a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		row := diagnosticFields{"ipv4Interface": ids.id(a.IfIndex), "ipv6Interface": ids.id(a.Ipv6IfIndex), "type": a.IfType, "ipv4Metric": a.Ipv4Metric, "ipv6Metric": a.Ipv6Metric}
		info := windows.MibIfRow2{InterfaceLuid: a.Luid}
		if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &info); err == nil {
			row["hardware"] = info.InterfaceAndOperStatusFlags&1 != 0
		} else {
			ids.fieldError(row, "hardware", err)
		}
		addresses := map[string]int{}
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			if u.Address.IP().To4() != nil {
				addresses["ipv4"]++
			} else {
				addresses["ipv6"]++
			}
		}
		row["addresses"] = addresses
		dns := []diagnosticFields{}
		for d := a.FirstDnsServerAddress; d != nil; d = d.Next {
			if ip, ok := netip.AddrFromSlice(d.Address.IP()); ok {
				dns = append(dns, diagnosticAddress(ip))
			}
		}
		row["dns"] = dns
		rows = append(rows, row)
	}
	return rows, nil
}

func (ids *diagnosticInterfaces) routes() ([]diagnosticFields, error) {
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_UNSPEC, &table); err != nil {
		return nil, err
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	rows := []diagnosticFields{}
	for _, r := range table.Rows() {
		p := r.DestinationPrefix
		var ip netip.Addr
		switch p.Prefix.Family {
		case windows.AF_INET:
			ip = netip.AddrFrom4((*windows.RawSockaddrInet4)(unsafe.Pointer(&p.Prefix)).Addr)
		case windows.AF_INET6:
			ip = netip.AddrFrom16((*windows.RawSockaddrInet6)(unsafe.Pointer(&p.Prefix)).Addr)
		default:
			continue
		}
		if p.PrefixLength > 1 && !(ip.IsLoopback() && (p.PrefixLength == 8 || ip.String() == gatewayIP || ip.String() == legacyGatewayIP || ip.Is6())) {
			continue
		}
		if len(rows) >= 64 {
			return rows, errDiagnosticTruncated
		}
		rows = append(rows, diagnosticFields{"interface": ids.id(r.InterfaceIndex), "prefix": netip.PrefixFrom(ip, int(p.PrefixLength)).Masked().String(), "metric": r.Metric})
	}
	return rows, nil
}

func (ids *diagnosticInterfaces) cachedDNS(qtype uint16) ([]diagnosticFields, error) {
	// DNS_QUERY_NO_WIRE_QUERY | DNS_QUERY_TREAT_AS_FQDN. Never fall back to
	// a normal lookup when Windows cannot supply the cache entry.
	const cacheOnly = 0x10 | 0x1000
	var first *windows.DNSRecord
	err := windows.DnsQuery(catalogmeta.UdonHost, qtype, cacheOnly, nil, &first, nil)
	if first != nil {
		defer windows.DnsRecordListFree(first, 1)
	}
	return ids.cachedDNSRows(qtype, first, err)
}

func (ids *diagnosticInterfaces) cachedDNSRows(qtype uint16, first *windows.DNSRecord, err error) ([]diagnosticFields, error) {
	rows := []diagnosticFields{}
	switch err {
	case nil:
	case windows.DNS_ERROR_RCODE_NAME_ERROR, windows.DNS_INFO_NO_RECORDS, windows.DNS_ERROR_RECORD_DOES_NOT_EXIST:
		return rows, nil
	default:
		return nil, err
	}
	for r := first; r != nil; r = r.Next {
		if r.Type != qtype || (r.Length != 4 && r.Length != 16) {
			continue
		}
		if len(rows) == 16 {
			return rows, errDiagnosticTruncated
		}
		ip, _ := netip.AddrFromSlice(r.Data[:r.Length])
		row := ids.target(ip)
		row["ttlSeconds"] = r.Ttl
		rows = append(rows, row)
	}
	return rows, nil
}
