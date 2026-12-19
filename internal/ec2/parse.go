package ec2

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func listIndexed(q url.Values, base string) []string {
	var out []string
	for i := 1; i < 100; i++ {
		v := strings.TrimSpace(q.Get(fmt.Sprintf("%s.%d", base, i)))
		if v == "" {
			break
		}
		out = append(out, v)
	}
	return out
}

type nameValuesFilter struct {
	Name   string
	Values []string
}

func parseFilters(q url.Values) []nameValuesFilter {
	if fs := parseFilterPrefix(q, "Filter", "Value"); len(fs) > 0 {
		return fs
	}
	return parseFilterPrefix(q, "Filters", "Values")
}

func parseFilterPrefix(q url.Values, prefix, valueKey string) []nameValuesFilter {
	var fs []nameValuesFilter
	for i := 1; i < 100; i++ {
		name := strings.TrimSpace(q.Get(fmt.Sprintf("%s.%d.Name", prefix, i)))
		if name == "" {
			break
		}
		var vals []string
		for j := 1; j < 100; j++ {
			v := strings.TrimSpace(q.Get(fmt.Sprintf("%s.%d.%s.%d", prefix, i, valueKey, j)))
			if v == "" {
				// AWS Query uses Value; accept the other spelling too.
				alt := "Values"
				if valueKey == "Values" {
					alt = "Value"
				}
				v = strings.TrimSpace(q.Get(fmt.Sprintf("%s.%d.%s.%d", prefix, i, alt, j)))
			}
			if v == "" {
				break
			}
			vals = append(vals, v)
		}
		fs = append(fs, nameValuesFilter{Name: name, Values: vals})
	}
	return fs
}

func parseTags(q url.Values) map[string]string {
	tags := map[string]string{}
	for m := 1; m < 100; m++ {
		k := strings.TrimSpace(q.Get(fmt.Sprintf("Tag.%d.Key", m)))
		if k == "" {
			break
		}
		tags[k] = strings.TrimSpace(q.Get(fmt.Sprintf("Tag.%d.Value", m)))
	}
	return tags
}

func parseResourceIDs(q url.Values) []string {
	ids := listIndexed(q, "ResourceId")
	if len(ids) == 0 {
		if id := strings.TrimSpace(q.Get("ResourceId")); id != "" {
			ids = []string{id}
		}
	}
	return ids
}

func parseTagSpecifications(q url.Values, resourceType string) map[string]string {
	tags := map[string]string{}
	for n := 1; n < 50; n++ {
		rt := strings.TrimSpace(q.Get(fmt.Sprintf("TagSpecification.%d.ResourceType", n)))
		if rt == "" {
			if n == 1 && strings.TrimSpace(q.Get("TagSpecification.1.Tags.1.Key")) == "" {
				break
			}
			continue
		}
		if resourceType != "" && !strings.EqualFold(rt, resourceType) {
			continue
		}
		for m := 1; m < 50; m++ {
			k := strings.TrimSpace(q.Get(fmt.Sprintf("TagSpecification.%d.Tag.%d.Key", n, m)))
			if k == "" {
				k = strings.TrimSpace(q.Get(fmt.Sprintf("TagSpecification.%d.Tags.%d.Key", n, m)))
			}
			if k == "" {
				break
			}
			v := strings.TrimSpace(q.Get(fmt.Sprintf("TagSpecification.%d.Tag.%d.Value", n, m)))
			if v == "" {
				v = strings.TrimSpace(q.Get(fmt.Sprintf("TagSpecification.%d.Tags.%d.Value", n, m)))
			}
			tags[k] = v
		}
	}
	return tags
}

func parseIpPermissions(q url.Values) ([]ingressRule, error) {
	var rules []ingressRule
	for n := 1; n < 50; n++ {
		prefix := fmt.Sprintf("IpPermissions.%d", n)
		proto := strings.TrimSpace(q.Get(prefix + ".IpProtocol"))
		if proto == "" {
			if n == 1 && strings.TrimSpace(q.Get("IpProtocol")) != "" {
				expanded, err := permissionsFromPrefix(q, "")
				if err != nil {
					return nil, err
				}
				return expanded, nil
			}
			break
		}
		expanded, err := permissionsFromPrefix(q, prefix)
		if err != nil {
			return nil, err
		}
		rules = append(rules, expanded...)
	}
	return rules, nil
}

func permissionsFromPrefix(q url.Values, prefix string) ([]ingressRule, error) {
	p := func(suffix string) string {
		if prefix == "" {
			return strings.TrimSpace(q.Get(suffix))
		}
		return strings.TrimSpace(q.Get(prefix + "." + suffix))
	}
	proto := p("IpProtocol")
	if proto == "" {
		return nil, fmt.Errorf("missing protocol")
	}
	base := ingressRule{Protocol: proto}
	if fp := p("FromPort"); fp != "" {
		x, err := strconv.Atoi(fp)
		if err != nil {
			return nil, fmt.Errorf("FromPort")
		}
		base.FromPort = x
	}
	if tp := p("ToPort"); tp != "" {
		x, err := strconv.Atoi(tp)
		if err != nil {
			return nil, fmt.Errorf("ToPort")
		}
		base.ToPort = x
	}
	var out []ingressRule
	rangePrefix := prefix
	for m := 1; m < 50; m++ {
		var c string
		if rangePrefix == "" {
			c = strings.TrimSpace(q.Get(fmt.Sprintf("IpRanges.%d.CidrIp", m)))
			if c == "" {
				c = strings.TrimSpace(q.Get("CidrIp"))
				if c == "" || m > 1 {
					break
				}
			}
		} else {
			c = strings.TrimSpace(q.Get(fmt.Sprintf("%s.IpRanges.%d.CidrIp", rangePrefix, m)))
		}
		if c == "" {
			break
		}
		r := base
		r.CidrIPv4 = c
		out = append(out, r)
	}
	for m := 1; m < 50; m++ {
		var c string
		if rangePrefix == "" {
			c = strings.TrimSpace(q.Get(fmt.Sprintf("Ipv6Ranges.%d.CidrIpv6", m)))
		} else {
			c = strings.TrimSpace(q.Get(fmt.Sprintf("%s.Ipv6Ranges.%d.CidrIpv6", rangePrefix, m)))
		}
		if c == "" {
			break
		}
		r := base
		r.CidrIPv6 = c
		out = append(out, r)
	}
	for m := 1; m < 50; m++ {
		var gid string
		if rangePrefix == "" {
			gid = strings.TrimSpace(q.Get(fmt.Sprintf("Groups.%d.GroupId", m)))
		} else {
			gid = strings.TrimSpace(q.Get(fmt.Sprintf("%s.Groups.%d.GroupId", rangePrefix, m)))
		}
		if gid == "" {
			break
		}
		r := base
		r.SourceGroupID = gid
		out = append(out, r)
	}
	if len(out) == 0 {
		base.CidrIPv4 = "0.0.0.0/0"
		out = append(out, base)
	}
	return out, nil
}

func parseBoolAttr(q url.Values, key string) (bool, bool) {
	v := strings.TrimSpace(q.Get(key))
	if v == "" {
		v = strings.TrimSpace(q.Get(key + ".Value"))
	}
	if v == "" {
		return false, false
	}
	return strings.EqualFold(v, "true") || v == "1", true
}

func parseMinMaxCount(q url.Values) (minC, maxC int, err error) {
	minC, maxC = 1, 1
	if s := strings.TrimSpace(q.Get("MinCount")); s != "" {
		minC, err = strconv.Atoi(s)
		if err != nil || minC < 1 {
			return 0, 0, fmt.Errorf("MinCount")
		}
	}
	if s := strings.TrimSpace(q.Get("MaxCount")); s != "" {
		maxC, err = strconv.Atoi(s)
		if err != nil || maxC < 1 {
			return 0, 0, fmt.Errorf("MaxCount")
		}
	}
	if minC != 1 || maxC != 1 {
		return 0, 0, fmt.Errorf("only a single instance (MinCount=MaxCount=1) is supported")
	}
	return minC, maxC, nil
}

func containsFold(slice []string, s string) bool {
	for _, x := range slice {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
