package dnsserver

import (
	"encoding/binary"
	"strings"
)

const (
	dnsHeaderLen      = 12
	dnsTypeA          = 1
	dnsTypeCNAME      = 5
	dnsTypeTXT        = 16
	dnsTypeAAAA       = 28
	dnsTypeSVCB       = 64
	dnsTypeHTTPS      = 65
	maxFlattenAnswers = 24
)

type dnsQuestion struct {
	name  string
	typ   uint16
	class uint16
	raw   []byte
}

type dnsRR struct {
	name   string
	typ    uint16
	class  uint16
	ttl    uint32
	rdata  []byte
	target string
}

// flattenCNAME rewrites A/AAAA responses that contain CNAME chains so the
// requested name receives the final addresses directly. macOS mDNSResponder
// otherwise follows CNAME targets outside the /etc/resolver suffix through
// the default resolver, which can return the wired gateway's fake-IP.
func flattenCNAME(query, resp []byte) []byte {
	question, ok := parseDNSQuestion(query)
	if !ok {
		return resp
	}
	if len(resp) < dnsHeaderLen || resp[0] != query[0] || resp[1] != query[1] {
		return resp
	}
	responseQuestion, answers, ok := parseDNSResponse(resp)
	if !ok || !strings.EqualFold(responseQuestion.name, question.name) {
		return resp
	}

	cnames := make(map[string]dnsRR)
	records := make(map[string][]dnsRR)
	for _, rr := range answers {
		owner := canonicalDNSName(rr.name)
		if rr.typ == dnsTypeCNAME && rr.target != "" {
			if _, exists := cnames[owner]; !exists {
				cnames[owner] = rr
			}
		}
		if rr.typ == question.typ && rr.class == question.class {
			records[owner] = append(records[owner], rr)
		}
	}

	current := canonicalDNSName(question.name)
	seen := make(map[string]bool)
	minTTL := ^uint32(0)
	hasCNAME := false
	for i := 0; i < 16; i++ {
		rr, exists := cnames[current]
		if !exists || seen[current] {
			break
		}
		hasCNAME = true
		seen[current] = true
		if rr.ttl < minTTL {
			minTTL = rr.ttl
		}
		current = canonicalDNSName(rr.target)
	}
	if !hasCNAME {
		return resp
	}
	final := records[current]
	if len(final) == 0 {
		return emptyDNSResponse(question, resp)
	}
	if !canFlattenType(question.typ) {
		return emptyDNSResponse(question, resp)
	}
	if len(final) > maxFlattenAnswers {
		final = final[:maxFlattenAnswers]
	}

	flags := binary.BigEndian.Uint16(resp[2:4])
	flags &^= 0x0200
	out := make([]byte, dnsHeaderLen, dnsHeaderLen+len(question.raw)+len(final)*16)
	copy(out[:2], resp[:2])
	binary.BigEndian.PutUint16(out[2:4], flags)
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], uint16(len(final)))
	out = append(out, question.raw...)
	for _, rr := range final {
		ttl := rr.ttl
		if minTTL != ^uint32(0) && minTTL < ttl {
			ttl = minTTL
		}
		out = append(out, 0xC0, 0x0C)
		var meta [10]byte
		binary.BigEndian.PutUint16(meta[0:2], rr.typ)
		binary.BigEndian.PutUint16(meta[2:4], rr.class)
		binary.BigEndian.PutUint32(meta[4:8], ttl)
		binary.BigEndian.PutUint16(meta[8:10], uint16(len(rr.rdata)))
		out = append(out, meta[:]...)
		out = append(out, rr.rdata...)
	}
	return out
}

func canFlattenType(typ uint16) bool {
	switch typ {
	case dnsTypeA, dnsTypeAAAA, dnsTypeTXT, dnsTypeSVCB, dnsTypeHTTPS:
		return true
	default:
		return false
	}
}

func emptyDNSResponse(question dnsQuestion, resp []byte) []byte {
	flags := binary.BigEndian.Uint16(resp[2:4])
	flags &^= 0x0200
	out := make([]byte, dnsHeaderLen, dnsHeaderLen+len(question.raw))
	copy(out[:2], resp[:2])
	binary.BigEndian.PutUint16(out[2:4], flags)
	binary.BigEndian.PutUint16(out[4:6], 1)
	return append(out, question.raw...)
}

func parseDNSQuestion(msg []byte) (dnsQuestion, bool) {
	if len(msg) < dnsHeaderLen || binary.BigEndian.Uint16(msg[4:6]) != 1 {
		return dnsQuestion{}, false
	}
	name, next, ok := readDNSName(msg, dnsHeaderLen)
	if !ok || next+4 > len(msg) {
		return dnsQuestion{}, false
	}
	return dnsQuestion{
		name:  name,
		typ:   binary.BigEndian.Uint16(msg[next : next+2]),
		class: binary.BigEndian.Uint16(msg[next+2 : next+4]),
		raw:   append([]byte(nil), msg[dnsHeaderLen:next+4]...),
	}, true
}

func parseDNSResponse(msg []byte) (dnsQuestion, []dnsRR, bool) {
	question, ok := parseDNSQuestion(msg)
	if !ok {
		return dnsQuestion{}, nil, false
	}
	off := dnsHeaderLen + len(question.raw)
	answers := make([]dnsRR, 0, binary.BigEndian.Uint16(msg[6:8]))
	count := int(binary.BigEndian.Uint16(msg[6:8]))
	for i := 0; i < count; i++ {
		name, next, nameOK := readDNSName(msg, off)
		if !nameOK || next+10 > len(msg) {
			return dnsQuestion{}, nil, false
		}
		typ := binary.BigEndian.Uint16(msg[next : next+2])
		class := binary.BigEndian.Uint16(msg[next+2 : next+4])
		ttl := binary.BigEndian.Uint32(msg[next+4 : next+8])
		rdlen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
		rstart := next + 10
		rend := rstart + rdlen
		if rend > len(msg) {
			return dnsQuestion{}, nil, false
		}
		rr := dnsRR{name: name, typ: typ, class: class, ttl: ttl}
		if typ == dnsTypeCNAME {
			target, _, targetOK := readDNSName(msg, rstart)
			if !targetOK {
				return dnsQuestion{}, nil, false
			}
			rr.target = target
		} else {
			rr.rdata = append([]byte(nil), msg[rstart:rend]...)
		}
		answers = append(answers, rr)
		off = rend
	}
	return question, answers, true
}

func readDNSName(msg []byte, off int) (string, int, bool) {
	if off < 0 || off >= len(msg) {
		return "", 0, false
	}
	var labels []string
	pos := off
	end := -1
	jumps := 0
	for {
		if pos >= len(msg) {
			return "", 0, false
		}
		n := int(msg[pos])
		switch n & 0xC0 {
		case 0x00:
			pos++
			if n == 0 {
				if end < 0 {
					end = pos
				}
				return strings.Join(labels, "."), end, true
			}
			if n > 63 || pos+n > len(msg) {
				return "", 0, false
			}
			labels = append(labels, string(msg[pos:pos+n]))
			pos += n
		case 0xC0:
			if pos+1 >= len(msg) {
				return "", 0, false
			}
			if end < 0 {
				end = pos + 2
			}
			jumps++
			if jumps > 64 {
				return "", 0, false
			}
			pos = int(n&0x3F)<<8 | int(msg[pos+1])
		default:
			return "", 0, false
		}
	}
}

func canonicalDNSName(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, "."))
}
