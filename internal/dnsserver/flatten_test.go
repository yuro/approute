package dnsserver

import (
	"encoding/binary"
	"net"
	"testing"
)

func encodeDNSName(name string) []byte {
	var out []byte
	start := 0
	for i := 0; i <= len(name); i++ {
		if i == len(name) || name[i] == '.' {
			if i > start {
				out = append(out, byte(i-start))
				out = append(out, name[start:i]...)
			}
			start = i + 1
		}
	}
	return append(out, 0)
}

func makeDNSQuery(name string, typ uint16) []byte {
	out := make([]byte, dnsHeaderLen)
	binary.BigEndian.PutUint16(out[0:2], 0x1234)
	binary.BigEndian.PutUint16(out[2:4], 0x0100)
	binary.BigEndian.PutUint16(out[4:6], 1)
	out = append(out, encodeDNSName(name)...)
	var meta [4]byte
	binary.BigEndian.PutUint16(meta[0:2], typ)
	binary.BigEndian.PutUint16(meta[2:4], 1)
	return append(out, meta[:]...)
}

func appendRR(out []byte, name []byte, typ uint16, ttl uint32, rdata []byte) []byte {
	out = append(out, name...)
	var meta [10]byte
	binary.BigEndian.PutUint16(meta[0:2], typ)
	binary.BigEndian.PutUint16(meta[2:4], 1)
	binary.BigEndian.PutUint32(meta[4:8], ttl)
	binary.BigEndian.PutUint16(meta[8:10], uint16(len(rdata)))
	out = append(out, meta[:]...)
	return append(out, rdata...)
}

func makeCNAMEChainResponse() ([]byte, []byte) {
	query := makeDNSQuery("www.feishu.cn", dnsTypeA)
	out := make([]byte, dnsHeaderLen)
	binary.BigEndian.PutUint16(out[0:2], 0x1234)
	binary.BigEndian.PutUint16(out[2:4], 0x8180)
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], 4)
	out = append(out, encodeDNSName("www.feishu.cn")...)
	out = append(out, 0, 1, 0, 1)
	out = appendRR(out, []byte{0xC0, 0x0C}, dnsTypeCNAME, 900, encodeDNSName("www.feishu.cn.bytedns1.com"))
	out = appendRR(out, encodeDNSName("www.feishu.cn.bytedns1.com"), dnsTypeCNAME, 600, encodeDNSName("www.feishu.cn.queniurc.com"))
	out = appendRR(out, encodeDNSName("www.feishu.cn.queniurc.com"), dnsTypeA, 300, net.ParseIP("120.232.247.126").To4())
	out = appendRR(out, encodeDNSName("www.feishu.cn.queniurc.com"), dnsTypeA, 300, net.ParseIP("120.232.98.119").To4())
	return query, out
}

func TestFlattenCNAME(t *testing.T) {
	query, response := makeCNAMEChainResponse()
	got := flattenCNAME(query, response)
	question, answers, ok := parseDNSResponse(got)
	if !ok {
		t.Fatal("flattened response did not parse")
	}
	if question.name != "www.feishu.cn" || question.typ != dnsTypeA {
		t.Fatalf("unexpected question: %+v", question)
	}
	if len(answers) != 2 {
		t.Fatalf("answers=%d, want 2", len(answers))
	}
	for _, rr := range answers {
		if rr.typ != dnsTypeA || canonicalDNSName(rr.name) != "www.feishu.cn" {
			t.Fatalf("answer not flattened: %+v", rr)
		}
		if rr.ttl != 300 {
			t.Fatalf("ttl=%d, want 300", rr.ttl)
		}
	}
	if gotIP := net.IP(answers[0].rdata).String(); gotIP != "120.232.247.126" {
		t.Fatalf("first IP=%s", gotIP)
	}
	if gotIP := net.IP(answers[1].rdata).String(); gotIP != "120.232.98.119" {
		t.Fatalf("second IP=%s", gotIP)
	}
}

func TestFlattenCNAMELeavesNonCNAMEUntouched(t *testing.T) {
	query := makeDNSQuery("example.com", dnsTypeA)
	response := append([]byte(nil), query...)
	binary.BigEndian.PutUint16(response[2:4], 0x8180)
	binary.BigEndian.PutUint16(response[6:8], 1)
	response = appendRR(response, []byte{0xC0, 0x0C}, dnsTypeA, 300, net.ParseIP("104.20.23.154").To4())
	got := flattenCNAME(query, response)
	if string(got) != string(response) {
		t.Fatal("non-CNAME response was modified")
	}
}

func TestFlattenCNAMERemovesCNAMEFromNegativeAAAA(t *testing.T) {
	query := makeDNSQuery("www.feishu.cn", dnsTypeAAAA)
	out := make([]byte, dnsHeaderLen)
	binary.BigEndian.PutUint16(out[0:2], 0x1234)
	binary.BigEndian.PutUint16(out[2:4], 0x8180)
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], 2)
	out = append(out, encodeDNSName("www.feishu.cn")...)
	out = append(out, 0, 28, 0, 1)
	out = appendRR(out, []byte{0xC0, 0x0C}, dnsTypeCNAME, 900, encodeDNSName("www.feishu.cn.bytedns1.com"))
	out = appendRR(out, encodeDNSName("www.feishu.cn.bytedns1.com"), dnsTypeCNAME, 900, encodeDNSName("www.feishu.cn.queniurc.com"))
	got := flattenCNAME(query, out)
	_, answers, ok := parseDNSResponse(got)
	if !ok {
		t.Fatal("response did not parse")
	}
	if len(answers) != 0 {
		t.Fatalf("answers=%d, want 0 to prevent CNAME follow", len(answers))
	}
	if binary.BigEndian.Uint16(got[4:6]) != 1 || binary.BigEndian.Uint16(got[6:8]) != 0 {
		t.Fatalf("unexpected header: %x", got[:12])
	}
}

func TestFlattenCNAMERemovesCNAMEFromHTTPS(t *testing.T) {
	query := makeDNSQuery("open.feishu.cn", dnsTypeHTTPS)
	out := make([]byte, dnsHeaderLen)
	binary.BigEndian.PutUint16(out[0:2], 0x1234)
	binary.BigEndian.PutUint16(out[2:4], 0x8180)
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], 1)
	out = append(out, encodeDNSName("open.feishu.cn")...)
	out = append(out, 0, 65, 0, 1)
	out = appendRR(out, []byte{0xC0, 0x0C}, dnsTypeCNAME, 900, encodeDNSName("open.feishu.cn.bytedns1.com"))
	got := flattenCNAME(query, out)
	_, answers, ok := parseDNSResponse(got)
	if !ok {
		t.Fatal("response did not parse")
	}
	if len(answers) != 0 {
		t.Fatalf("answers=%d, want 0 to prevent CNAME follow", len(answers))
	}
}
