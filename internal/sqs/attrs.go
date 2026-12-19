package sqs

import (
	"net/url"
	"strconv"
	"strings"
)

func queueARN(region, name string) string {
	return "arn:aws:sqs:" + region + ":" + placeholderAcct + ":" + name
}

func parseIndexedValues(q url.Values, prefix string) []string {
	var out []string
	for i := 1; ; i++ {
		v := strings.TrimSpace(q.Get(prefix + "." + strconv.Itoa(i)))
		if v == "" {
			break
		}
		out = append(out, v)
	}
	return out
}

func parseNameValueAttrs(q url.Values, prefix string) map[string]string {
	out := make(map[string]string)
	for i := 1; ; i++ {
		n := strings.TrimSpace(q.Get(prefix + "." + strconv.Itoa(i) + ".Name"))
		if n == "" {
			break
		}
		out[n] = q.Get(prefix + "." + strconv.Itoa(i) + ".Value")
	}
	return out
}

func parseKeyValueTags(q url.Values, prefix string) map[string]string {
	out := make(map[string]string)
	for i := 1; ; i++ {
		k := strings.TrimSpace(q.Get(prefix + "." + strconv.Itoa(i) + ".Key"))
		if k == "" {
			break
		}
		out[k] = q.Get(prefix + "." + strconv.Itoa(i) + ".Value")
	}
	return out
}

func selectQueueAttributes(all map[string]string, names []string) map[string]string {
	if len(names) == 0 {
		return map[string]string{}
	}
	for _, n := range names {
		if n == "All" {
			out := make(map[string]string, len(all))
			for k, v := range all {
				out[k] = v
			}
			return out
		}
	}
	out := make(map[string]string)
	for _, n := range names {
		if v, ok := all[n]; ok {
			out[n] = v
		}
	}
	return out
}

func withQueueARN(region, name string, attrs map[string]string) map[string]string {
	if attrs == nil {
		attrs = make(map[string]string)
	}
	attrs["QueueArn"] = queueARN(region, name)
	return attrs
}
