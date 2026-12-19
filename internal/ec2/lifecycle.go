package ec2

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

func tagsToXML(tags map[string]string) tagSetXML {
	var items []tagItemXML
	for k, v := range tags {
		items = append(items, tagItemXML{Key: k, Value: v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	return tagSetXML{Items: items}
}

func vpcDNS(v vpcRec) (support, hostnames, metrics bool) {
	if !v.DNSConfigured {
		return true, false, false
	}
	return v.EnableDNSSupport, v.EnableDNSHostnames, v.EnableNetworkAddressUsageMetrics
}

func securityGroupMatchesFilters(sg securityGroupRec, filters []nameValuesFilter) bool {
	for _, f := range filters {
		if len(f.Values) == 0 {
			continue
		}
		ok := false
		switch f.Name {
		case "group-id":
			ok = containsFold(f.Values, sg.ID)
		case "group-name":
			ok = containsFold(f.Values, sg.Name)
		case "vpc-id":
			ok = containsFold(f.Values, sg.VpcID)
		case "description":
			ok = containsFold(f.Values, sg.Description)
		default:
			if strings.HasPrefix(f.Name, "tag:") {
				ok = containsFold(f.Values, sg.Tags[strings.TrimPrefix(f.Name, "tag:")])
			} else {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

type boolResponse struct {
	XMLName   xml.Name `xml:""`
	Xmlns     string   `xml:"xmlns,attr"`
	RequestId string   `xml:"requestId"`
	Return    bool     `xml:"return"`
}

func writeReturnTrue(w http.ResponseWriter, rid, root string) {
	writeXML(w, http.StatusOK, rid, boolResponse{XMLName: xml.Name{Local: root}, Xmlns: ec2XMLNS, RequestId: rid, Return: true})
}

func (s *Service) importKeyPair(w http.ResponseWriter, q url.Values, region, rid string) {
	name := strings.TrimSpace(q.Get("KeyName"))
	material := strings.TrimSpace(q.Get("PublicKeyMaterial"))
	if name == "" || material == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "KeyName and PublicKeyMaterial are required", rid)
		return
	}
	raw, err := base64.StdEncoding.DecodeString(material)
	if err != nil {
		// Some clients send the OpenSSH key without an extra encoding layer.
		raw = []byte(material)
	}
	pub := strings.TrimSpace(string(raw))
	if pub == "" {
		writeAPIError(w, http.StatusBadRequest, "InvalidKey.Format", "Public key is empty", rid)
		return
	}
	sum := md5.Sum(raw) //nolint:gosec // AWS EC2 fingerprint style
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02x", b)
	}
	fp := strings.Join(parts, ":")
	keyType := "rsa"
	switch {
	case strings.HasPrefix(pub, "ssh-ed25519"):
		keyType = "ed25519"
	case strings.HasPrefix(pub, "ecdsa-"):
		keyType = "ecdsa"
	}
	kid := newResourceID("key-")
	key := kpKey(region, name)
	tags := parseTagSpecifications(q, "key-pair")
	err = s.store.Update(func(st *diskState) error {
		if _, ok := st.KeyPairs[key]; ok {
			return errDupKeyPair
		}
		st.KeyPairs[key] = keyPairRec{
			Region: region, Name: name, KeyPairID: kid, Fingerprint: fp, KeyType: keyType, PublicKey: pub, Tags: tags,
		}
		return nil
	})
	if errors.Is(err, errDupKeyPair) {
		writeAPIError(w, http.StatusBadRequest, "InvalidKeyPair.Duplicate", "The keypair already exists", rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeXML(w, http.StatusOK, rid, importKeyPairResponse{
		Xmlns: ec2XMLNS, RequestId: rid, KeyName: name, KeyFingerprint: fp, KeyPairId: kid,
	})
}

type importKeyPairResponse struct {
	XMLName        xml.Name `xml:"ImportKeyPairResponse"`
	Xmlns          string   `xml:"xmlns,attr"`
	RequestId      string   `xml:"requestId"`
	KeyName        string   `xml:"keyName"`
	KeyFingerprint string   `xml:"keyFingerprint"`
	KeyPairId      string   `xml:"keyPairId"`
}

func (s *Service) describeKeyPairs(w http.ResponseWriter, q url.Values, region, rid string) {
	wantNames := listIndexed(q, "KeyName")
	wantIDs := listIndexed(q, "KeyPairId")
	st := s.store.Snapshot()
	if len(wantNames) > 0 {
		for _, name := range wantNames {
			kp, ok := st.KeyPairs[kpKey(region, name)]
			if !ok || kp.Region != region {
				writeAPIError(w, http.StatusBadRequest, "InvalidKeyPair.NotFound", fmt.Sprintf("The key pair %q does not exist", name), rid)
				return
			}
		}
	}
	if len(wantIDs) > 0 {
		found := map[string]bool{}
		for _, kp := range st.KeyPairs {
			if kp.Region == region {
				found[kp.KeyPairID] = true
			}
		}
		for _, id := range wantIDs {
			if !found[id] {
				writeAPIError(w, http.StatusBadRequest, "InvalidKeyPair.NotFound", fmt.Sprintf("The key pair %q does not exist", id), rid)
				return
			}
		}
	}
	var items []keyPairInfoXML
	for _, kp := range st.KeyPairs {
		if kp.Region != region {
			continue
		}
		if len(wantNames) > 0 && !containsFold(wantNames, kp.Name) {
			continue
		}
		if len(wantIDs) > 0 && !containsFold(wantIDs, kp.KeyPairID) {
			continue
		}
		kt := kp.KeyType
		if kt == "" {
			kt = "rsa"
		}
		items = append(items, keyPairInfoXML{
			KeyPairId: kp.KeyPairID, KeyName: kp.Name, KeyFingerprint: kp.Fingerprint, KeyType: kt,
			PublicKey: kp.PublicKey, TagSet: tagsToXML(kp.Tags),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].KeyName < items[j].KeyName })
	writeXML(w, http.StatusOK, rid, describeKeyPairsResponse{
		Xmlns: ec2XMLNS, RequestId: rid, KeySet: keyPairSetXML{Items: items},
	})
}

type describeKeyPairsResponse struct {
	XMLName   xml.Name      `xml:"DescribeKeyPairsResponse"`
	Xmlns     string        `xml:"xmlns,attr"`
	RequestId string        `xml:"requestId"`
	KeySet    keyPairSetXML `xml:"keySet"`
}

type keyPairSetXML struct {
	Items []keyPairInfoXML `xml:"item"`
}

type keyPairInfoXML struct {
	KeyPairId      string    `xml:"keyPairId"`
	KeyName        string    `xml:"keyName"`
	KeyFingerprint string    `xml:"keyFingerprint"`
	KeyType        string    `xml:"keyType"`
	PublicKey      string    `xml:"publicKey,omitempty"`
	TagSet         tagSetXML `xml:"tagSet,omitempty"`
}

func (s *Service) deleteKeyPair(w http.ResponseWriter, q url.Values, region, rid string) {
	name := strings.TrimSpace(q.Get("KeyName"))
	id := strings.TrimSpace(q.Get("KeyPairId"))
	if name == "" && id == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "KeyName or KeyPairId is required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		if name != "" {
			delete(st.KeyPairs, kpKey(region, name))
			return nil
		}
		for k, kp := range st.KeyPairs {
			if kp.Region == region && kp.KeyPairID == id {
				delete(st.KeyPairs, k)
				return nil
			}
		}
		return nil
	})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "DeleteKeyPairResponse")
}

func (s *Service) deleteVPC(w http.ResponseWriter, q url.Values, region, rid string) {
	id := strings.TrimSpace(q.Get("VpcId"))
	if id == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "VpcId is required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		v, ok := st.VPCs[id]
		if !ok || v.Region != region {
			return errVPCNotFound
		}
		for _, sb := range st.Subnets {
			if sb.VpcID == id {
				return errDependency
			}
		}
		for _, sg := range st.SecurityGroups {
			if sg.VpcID == id {
				return errDependency
			}
		}
		for _, in := range st.Instances {
			if in.Region == region && in.State != "terminated" {
				if sub, ok := st.Subnets[in.SubnetID]; ok && sub.VpcID == id {
					return errDependency
				}
			}
		}
		delete(st.VPCs, id)
		return nil
	})
	if errors.Is(err, errVPCNotFound) {
		writeAPIError(w, http.StatusBadRequest, "InvalidVpcID.NotFound", fmt.Sprintf("The vpc ID %q does not exist", id), rid)
		return
	}
	if errors.Is(err, errDependency) {
		writeAPIError(w, http.StatusBadRequest, "DependencyViolation", "The vpc has dependencies and cannot be deleted", rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "DeleteVpcResponse")
}

func (s *Service) deleteSubnet(w http.ResponseWriter, q url.Values, region, rid string) {
	id := strings.TrimSpace(q.Get("SubnetId"))
	if id == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "SubnetId is required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		sb, ok := st.Subnets[id]
		if !ok || sb.Region != region {
			return errSubnetNotFound
		}
		for _, in := range st.Instances {
			if in.SubnetID == id && in.State != "terminated" {
				return errDependency
			}
		}
		delete(st.Subnets, id)
		return nil
	})
	if errors.Is(err, errSubnetNotFound) {
		writeAPIError(w, http.StatusBadRequest, "InvalidSubnetID.NotFound", fmt.Sprintf("The subnet ID %q does not exist", id), rid)
		return
	}
	if errors.Is(err, errDependency) {
		writeAPIError(w, http.StatusBadRequest, "DependencyViolation", "The subnet has dependencies and cannot be deleted", rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "DeleteSubnetResponse")
}

func (s *Service) deleteSecurityGroup(w http.ResponseWriter, q url.Values, region, rid string) {
	id := strings.TrimSpace(q.Get("GroupId"))
	if id == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "GroupId is required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		sg, ok := st.SecurityGroups[id]
		if !ok || sg.Region != region {
			return errNotFoundSG
		}
		for _, in := range st.Instances {
			if in.State == "terminated" {
				continue
			}
			for _, gid := range in.SecurityGroupIDs {
				if gid == id {
					return errDependency
				}
			}
		}
		delete(st.SecurityGroups, id)
		return nil
	})
	if errors.Is(err, errNotFoundSG) {
		writeAPIError(w, http.StatusBadRequest, "InvalidGroup.NotFound", fmt.Sprintf("The security group %q does not exist", id), rid)
		return
	}
	if errors.Is(err, errDependency) {
		writeAPIError(w, http.StatusBadRequest, "DependencyViolation", "resource sg has a dependent object", rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "DeleteSecurityGroupResponse")
}

type attrBoolXML struct {
	Value bool `xml:"value"`
}

type describeVPCAttributeResponse struct {
	XMLName                          xml.Name     `xml:"DescribeVpcAttributeResponse"`
	Xmlns                            string       `xml:"xmlns,attr"`
	RequestId                        string       `xml:"requestId"`
	VpcId                            string       `xml:"vpcId"`
	EnableDnsSupport                 *attrBoolXML `xml:"enableDnsSupport,omitempty"`
	EnableDnsHostnames               *attrBoolXML `xml:"enableDnsHostnames,omitempty"`
	EnableNetworkAddressUsageMetrics *attrBoolXML `xml:"enableNetworkAddressUsageMetrics,omitempty"`
}

func (s *Service) describeVPCAttribute(w http.ResponseWriter, q url.Values, region, rid string) {
	id := strings.TrimSpace(q.Get("VpcId"))
	attr := strings.TrimSpace(q.Get("Attribute"))
	st := s.store.Snapshot()
	v, ok := st.VPCs[id]
	if !ok || v.Region != region {
		writeAPIError(w, http.StatusBadRequest, "InvalidVpcID.NotFound", fmt.Sprintf("The vpc ID %q does not exist", id), rid)
		return
	}
	support, hostnames, metrics := vpcDNS(v)
	resp := describeVPCAttributeResponse{Xmlns: ec2XMLNS, RequestId: rid, VpcId: id}
	switch attr {
	case "enableDnsSupport":
		resp.EnableDnsSupport = &attrBoolXML{Value: support}
	case "enableDnsHostnames":
		resp.EnableDnsHostnames = &attrBoolXML{Value: hostnames}
	case "enableNetworkAddressUsageMetrics":
		resp.EnableNetworkAddressUsageMetrics = &attrBoolXML{Value: metrics}
	default:
		writeAPIError(w, http.StatusBadRequest, "InvalidParameterValue", "unsupported Attribute "+attr, rid)
		return
	}
	writeXML(w, http.StatusOK, rid, resp)
}

func (s *Service) modifyVPCAttribute(w http.ResponseWriter, q url.Values, region, rid string) {
	id := strings.TrimSpace(q.Get("VpcId"))
	if id == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "VpcId is required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		v, ok := st.VPCs[id]
		if !ok || v.Region != region {
			return errVPCNotFound
		}
		support, hostnames, metrics := vpcDNS(v)
		v.EnableDNSSupport, v.EnableDNSHostnames, v.EnableNetworkAddressUsageMetrics = support, hostnames, metrics
		v.DNSConfigured = true
		if b, ok := parseBoolAttr(q, "EnableDnsSupport"); ok {
			v.EnableDNSSupport = b
		}
		if b, ok := parseBoolAttr(q, "EnableDnsHostnames"); ok {
			v.EnableDNSHostnames = b
		}
		if b, ok := parseBoolAttr(q, "EnableNetworkAddressUsageMetrics"); ok {
			v.EnableNetworkAddressUsageMetrics = b
		}
		st.VPCs[id] = v
		return nil
	})
	if errors.Is(err, errVPCNotFound) {
		writeAPIError(w, http.StatusBadRequest, "InvalidVpcID.NotFound", fmt.Sprintf("The vpc ID %q does not exist", id), rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "ModifyVpcAttributeResponse")
}

func (s *Service) modifySubnetAttribute(w http.ResponseWriter, q url.Values, region, rid string) {
	id := strings.TrimSpace(q.Get("SubnetId"))
	if id == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "SubnetId is required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		sb, ok := st.Subnets[id]
		if !ok || sb.Region != region {
			return errSubnetNotFound
		}
		if b, ok := parseBoolAttr(q, "MapPublicIpOnLaunch"); ok {
			sb.MapPublicIPOnLaunch = b
		}
		st.Subnets[id] = sb
		return nil
	})
	if errors.Is(err, errSubnetNotFound) {
		writeAPIError(w, http.StatusBadRequest, "InvalidSubnetID.NotFound", fmt.Sprintf("The subnet ID %q does not exist", id), rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "ModifySubnetAttributeResponse")
}

func ruleEqual(a, b ingressRule) bool {
	return strings.EqualFold(a.Protocol, b.Protocol) && a.FromPort == b.FromPort && a.ToPort == b.ToPort &&
		a.CidrIPv4 == b.CidrIPv4 && a.CidrIPv6 == b.CidrIPv6 && a.SourceGroupID == b.SourceGroupID
}

func (s *Service) authorizeSecurityGroupEgress(w http.ResponseWriter, q url.Values, region, rid string) {
	s.mutateSGRules(w, q, region, rid, true, true, "AuthorizeSecurityGroupEgressResponse")
}

func (s *Service) revokeSecurityGroupIngress(w http.ResponseWriter, q url.Values, region, rid string) {
	s.mutateSGRules(w, q, region, rid, false, false, "RevokeSecurityGroupIngressResponse")
}

func (s *Service) revokeSecurityGroupEgress(w http.ResponseWriter, q url.Values, region, rid string) {
	s.mutateSGRules(w, q, region, rid, true, false, "RevokeSecurityGroupEgressResponse")
}

func (s *Service) mutateSGRules(w http.ResponseWriter, q url.Values, region, rid string, egress, add bool, root string) {
	sgid := strings.TrimSpace(q.Get("GroupId"))
	if sgid == "" {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "GroupId is required", rid)
		return
	}
	ruleIDs := listIndexed(q, "SecurityGroupRuleId")
	rules, err := parseIpPermissions(q)
	if add && (err != nil || len(rules) == 0) {
		writeAPIError(w, http.StatusBadRequest, "InvalidParameter", "IpPermissions required", rid)
		return
	}
	if !add && len(ruleIDs) == 0 && (err != nil || len(rules) == 0) {
		writeAPIError(w, http.StatusBadRequest, "InvalidParameter", "IpPermissions required", rid)
		return
	}
	err = s.store.Update(func(st *diskState) error {
		sg, ok := st.SecurityGroups[sgid]
		if !ok || sg.Region != region {
			return errNotFoundSG
		}
		cur := sg.Ingress
		if egress {
			cur = sg.Egress
		}
		if add {
			for i := range rules {
				if rules[i].RuleID == "" {
					rules[i].RuleID = newResourceID("sgr-")
				}
			}
			cur = append(cur, rules...)
		} else {
			var next []ingressRule
			for _, have := range cur {
				drop := false
				for _, id := range ruleIDs {
					if have.RuleID == id {
						drop = true
					}
				}
				for _, want := range rules {
					if ruleEqual(have, want) {
						drop = true
					}
				}
				if !drop {
					next = append(next, have)
				}
			}
			cur = next
		}
		if egress {
			sg.Egress = cur
		} else {
			sg.Ingress = cur
		}
		st.SecurityGroups[sgid] = sg
		return nil
	})
	if errors.Is(err, errNotFoundSG) {
		writeAPIError(w, http.StatusBadRequest, "InvalidGroup.NotFound", fmt.Sprintf("The security group %q does not exist", sgid), rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, root)
}

func (s *Service) describeSecurityGroupRules(w http.ResponseWriter, q url.Values, region, rid string) {
	wantIDs := listIndexed(q, "SecurityGroupRuleId")
	filters := parseFilters(q)
	st := s.store.Snapshot()
	var items []sgRuleXML
	appendRules := func(sg securityGroupRec, rules []ingressRule, egress bool) {
		for _, r := range rules {
			if len(wantIDs) > 0 && !containsFold(wantIDs, r.RuleID) {
				continue
			}
			if !ruleMatchesFilters(sg, r, filters) {
				continue
			}
			items = append(items, sgRuleXML{
				SecurityGroupRuleId: r.RuleID, GroupId: sg.ID, GroupOwnerId: "000000000000", IsEgress: egress,
				IpProtocol: r.Protocol, FromPort: r.FromPort, ToPort: r.ToPort,
				CidrIpv4: r.CidrIPv4, CidrIpv6: r.CidrIPv6,
			})
		}
	}
	for _, sg := range st.SecurityGroups {
		if sg.Region != region {
			continue
		}
		appendRules(sg, sg.Ingress, false)
		appendRules(sg, sg.Egress, true)
	}
	if len(wantIDs) > 0 && len(items) == 0 {
		writeAPIError(w, http.StatusBadRequest, "InvalidSecurityGroupRuleId.NotFound", "The security group rule does not exist", rid)
		return
	}
	writeXML(w, http.StatusOK, rid, describeSGRulesResponse{
		Xmlns: ec2XMLNS, RequestId: rid, SecurityGroupRuleSet: sgRuleSetXML{Items: items},
	})
}

func ruleMatchesFilters(sg securityGroupRec, r ingressRule, filters []nameValuesFilter) bool {
	for _, f := range filters {
		if len(f.Values) == 0 {
			continue
		}
		ok := false
		switch f.Name {
		case "group-id":
			ok = containsFold(f.Values, sg.ID)
		case "security-group-rule-id":
			ok = containsFold(f.Values, r.RuleID)
		default:
			ok = true
		}
		if !ok {
			return false
		}
	}
	return true
}

type describeSGRulesResponse struct {
	XMLName              xml.Name     `xml:"DescribeSecurityGroupRulesResponse"`
	Xmlns                string       `xml:"xmlns,attr"`
	RequestId            string       `xml:"requestId"`
	SecurityGroupRuleSet sgRuleSetXML `xml:"securityGroupRuleSet"`
}

type sgRuleSetXML struct {
	Items []sgRuleXML `xml:"item"`
}

type sgRuleXML struct {
	SecurityGroupRuleId string `xml:"securityGroupRuleId"`
	GroupId             string `xml:"groupId"`
	GroupOwnerId        string `xml:"groupOwnerId"`
	IsEgress            bool   `xml:"isEgress"`
	IpProtocol          string `xml:"ipProtocol"`
	FromPort            int    `xml:"fromPort"`
	ToPort              int    `xml:"toPort"`
	CidrIpv4            string `xml:"cidrIpv4,omitempty"`
	CidrIpv6            string `xml:"cidrIpv6,omitempty"`
}

type describeInstanceAttributeResponse struct {
	XMLName                           xml.Name       `xml:"DescribeInstanceAttributeResponse"`
	Xmlns                             string         `xml:"xmlns,attr"`
	RequestId                         string         `xml:"requestId"`
	InstanceId                        string         `xml:"instanceId"`
	InstanceInitiatedShutdownBehavior *attrStringXML `xml:"instanceInitiatedShutdownBehavior,omitempty"`
	DisableApiTermination             *attrBoolXML   `xml:"disableApiTermination,omitempty"`
	DisableApiStop                    *attrBoolXML   `xml:"disableApiStop,omitempty"`
	UserData                          *attrStringXML `xml:"userData,omitempty"`
	InstanceType                      *attrStringXML `xml:"instanceType,omitempty"`
}

type attrStringXML struct {
	Value string `xml:"value"`
}

func (s *Service) describeInstanceAttribute(w http.ResponseWriter, q url.Values, region, rid string) {
	id := strings.TrimSpace(q.Get("InstanceId"))
	attr := strings.TrimSpace(q.Get("Attribute"))
	st := s.store.Snapshot()
	in, ok := st.Instances[id]
	if !ok || in.Region != region {
		writeAPIError(w, http.StatusBadRequest, "InvalidInstanceID.NotFound", fmt.Sprintf("The instance ID %q does not exist", id), rid)
		return
	}
	resp := describeInstanceAttributeResponse{Xmlns: ec2XMLNS, RequestId: rid, InstanceId: id}
	switch attr {
	case "instanceInitiatedShutdownBehavior":
		v := in.ShutdownBehavior
		if v == "" {
			v = "stop"
		}
		resp.InstanceInitiatedShutdownBehavior = &attrStringXML{Value: v}
	case "disableApiTermination":
		resp.DisableApiTermination = &attrBoolXML{Value: in.DisableAPITermination}
	case "disableApiStop":
		resp.DisableApiStop = &attrBoolXML{Value: in.DisableAPIStop}
	case "userData":
		resp.UserData = &attrStringXML{Value: in.UserData}
	case "instanceType":
		v := in.InstanceType
		if v == "" {
			v = "t3.micro"
		}
		resp.InstanceType = &attrStringXML{Value: v}
	default:
		writeAPIError(w, http.StatusBadRequest, "InvalidParameterValue", "unsupported Attribute "+attr, rid)
		return
	}
	writeXML(w, http.StatusOK, rid, resp)
}

func (s *Service) describeInstanceTypes(w http.ResponseWriter, q url.Values, region, rid string) {
	want := listIndexed(q, "InstanceType")
	if len(want) == 0 {
		want = []string{"t3.micro"}
	}
	var items []instanceTypeXML
	for _, name := range want {
		items = append(items, instanceTypeXML{
			InstanceType:                  name,
			BurstablePerformanceSupported: strings.HasPrefix(name, "t2") || strings.HasPrefix(name, "t3") || strings.HasPrefix(name, "t4"),
		})
	}
	writeXML(w, http.StatusOK, rid, describeInstanceTypesResponse{
		Xmlns: ec2XMLNS, RequestId: rid, InstanceTypeSet: instanceTypeSetXML{Items: items},
	})
}

type describeInstanceTypesResponse struct {
	XMLName         xml.Name           `xml:"DescribeInstanceTypesResponse"`
	Xmlns           string             `xml:"xmlns,attr"`
	RequestId       string             `xml:"requestId"`
	InstanceTypeSet instanceTypeSetXML `xml:"instanceTypeSet"`
}

type instanceTypeSetXML struct {
	Items []instanceTypeXML `xml:"item"`
}

type instanceTypeXML struct {
	InstanceType                  string `xml:"instanceType"`
	BurstablePerformanceSupported bool   `xml:"burstablePerformanceSupported"`
}

func (s *Service) describeInstanceCreditSpecifications(w http.ResponseWriter, q url.Values, region, rid string) {
	ids := listIndexed(q, "InstanceId")
	st := s.store.Snapshot()
	var items []creditSpecXML
	for _, id := range ids {
		in, ok := st.Instances[id]
		if !ok || in.Region != region {
			writeAPIError(w, http.StatusBadRequest, "InvalidInstanceID.NotFound", fmt.Sprintf("The instance ID %q does not exist", id), rid)
			return
		}
		items = append(items, creditSpecXML{InstanceId: id, CpuCredits: "unlimited"})
	}
	writeXML(w, http.StatusOK, rid, describeCreditResponse{
		Xmlns: ec2XMLNS, RequestId: rid, InstanceCreditSpecificationSet: creditSetXML{Items: items},
	})
}

type describeCreditResponse struct {
	XMLName                        xml.Name     `xml:"DescribeInstanceCreditSpecificationsResponse"`
	Xmlns                          string       `xml:"xmlns,attr"`
	RequestId                      string       `xml:"requestId"`
	InstanceCreditSpecificationSet creditSetXML `xml:"instanceCreditSpecificationSet"`
}

type creditSetXML struct {
	Items []creditSpecXML `xml:"item"`
}

type creditSpecXML struct {
	InstanceId string `xml:"instanceId"`
	CpuCredits string `xml:"cpuCredits"`
}

func (s *Service) describeNetworkInterfaces(w http.ResponseWriter, q url.Values, region, rid string) {
	writeXML(w, http.StatusOK, rid, describeNIResponse{
		Xmlns: ec2XMLNS, RequestId: rid, NetworkInterfaceSet: niSetXML{},
	})
}

type describeNIResponse struct {
	XMLName             xml.Name `xml:"DescribeNetworkInterfacesResponse"`
	Xmlns               string   `xml:"xmlns,attr"`
	RequestId           string   `xml:"requestId"`
	NetworkInterfaceSet niSetXML `xml:"networkInterfaceSet"`
}

type niSetXML struct {
	Items []struct{} `xml:"item"`
}

func (s *Service) createTags(w http.ResponseWriter, q url.Values, region, rid string) {
	ids := parseResourceIDs(q)
	tags := parseTags(q)
	if len(ids) == 0 || len(tags) == 0 {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "ResourceId and Tag are required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		for _, id := range ids {
			if !applyTags(st, region, id, tags, false) {
				return fmt.Errorf("%w:%s", errTagTarget, id)
			}
		}
		return nil
	})
	if errors.Is(err, errTagTarget) || (err != nil && strings.Contains(err.Error(), errTagTarget.Error())) {
		writeAPIError(w, http.StatusBadRequest, "InvalidID", "resource not found", rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "CreateTagsResponse")
}

func (s *Service) deleteTags(w http.ResponseWriter, q url.Values, region, rid string) {
	ids := parseResourceIDs(q)
	tags := parseTags(q)
	if len(ids) == 0 {
		writeAPIError(w, http.StatusBadRequest, "MissingParameter", "ResourceId is required", rid)
		return
	}
	err := s.store.Update(func(st *diskState) error {
		for _, id := range ids {
			if !applyTags(st, region, id, tags, true) {
				return fmt.Errorf("%w:%s", errTagTarget, id)
			}
		}
		return nil
	})
	if err != nil && strings.Contains(err.Error(), errTagTarget.Error()) {
		writeAPIError(w, http.StatusBadRequest, "InvalidID", "resource not found", rid)
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "InternalError", err.Error(), rid)
		return
	}
	writeReturnTrue(w, rid, "DeleteTagsResponse")
}

func applyTags(st *diskState, region, id string, tags map[string]string, remove bool) bool {
	merge := func(dst *map[string]string) {
		if *dst == nil {
			*dst = map[string]string{}
		}
		if remove {
			if len(tags) == 0 {
				*dst = map[string]string{}
				return
			}
			for k := range tags {
				delete(*dst, k)
			}
			return
		}
		for k, v := range tags {
			(*dst)[k] = v
		}
	}
	if v, ok := st.VPCs[id]; ok && v.Region == region {
		merge(&v.Tags)
		st.VPCs[id] = v
		return true
	}
	if v, ok := st.Subnets[id]; ok && v.Region == region {
		merge(&v.Tags)
		st.Subnets[id] = v
		return true
	}
	if v, ok := st.SecurityGroups[id]; ok && v.Region == region {
		merge(&v.Tags)
		st.SecurityGroups[id] = v
		return true
	}
	if v, ok := st.Instances[id]; ok && v.Region == region {
		merge(&v.Tags)
		st.Instances[id] = v
		return true
	}
	for k, kp := range st.KeyPairs {
		if kp.Region == region && (kp.KeyPairID == id || kp.Name == id) {
			merge(&kp.Tags)
			st.KeyPairs[k] = kp
			return true
		}
	}
	return false
}

func (s *Service) describeTags(w http.ResponseWriter, q url.Values, region, rid string) {
	filters := parseFilters(q)
	st := s.store.Snapshot()
	var items []tagDescriptionXML
	add := func(id, rtype string, tags map[string]string) {
		for k, v := range tags {
			td := tagDescriptionXML{ResourceId: id, ResourceType: rtype, Key: k, Value: v}
			if tagMatchesFilters(td, filters) {
				items = append(items, td)
			}
		}
	}
	for _, v := range st.VPCs {
		if v.Region == region {
			add(v.ID, "vpc", v.Tags)
		}
	}
	for _, v := range st.Subnets {
		if v.Region == region {
			add(v.ID, "subnet", v.Tags)
		}
	}
	for _, v := range st.SecurityGroups {
		if v.Region == region {
			add(v.ID, "security-group", v.Tags)
		}
	}
	for _, v := range st.Instances {
		if v.Region == region {
			add(v.ID, "instance", v.Tags)
		}
	}
	for _, v := range st.KeyPairs {
		if v.Region == region {
			add(v.KeyPairID, "key-pair", v.Tags)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ResourceId != items[j].ResourceId {
			return items[i].ResourceId < items[j].ResourceId
		}
		return items[i].Key < items[j].Key
	})
	writeXML(w, http.StatusOK, rid, describeTagsResponse{
		Xmlns: ec2XMLNS, RequestId: rid, TagSet: tagDescSetXML{Items: items},
	})
}

func tagMatchesFilters(td tagDescriptionXML, filters []nameValuesFilter) bool {
	for _, f := range filters {
		if len(f.Values) == 0 {
			continue
		}
		ok := false
		switch f.Name {
		case "resource-id":
			ok = containsFold(f.Values, td.ResourceId)
		case "key":
			ok = containsFold(f.Values, td.Key)
		case "value":
			ok = containsFold(f.Values, td.Value)
		case "resource-type":
			ok = containsFold(f.Values, td.ResourceType)
		default:
			ok = true
		}
		if !ok {
			return false
		}
	}
	return true
}

type describeTagsResponse struct {
	XMLName   xml.Name      `xml:"DescribeTagsResponse"`
	Xmlns     string        `xml:"xmlns,attr"`
	RequestId string        `xml:"requestId"`
	TagSet    tagDescSetXML `xml:"tagSet"`
}

type tagDescSetXML struct {
	Items []tagDescriptionXML `xml:"item"`
}

type tagDescriptionXML struct {
	ResourceId   string `xml:"resourceId"`
	ResourceType string `xml:"resourceType"`
	Key          string `xml:"key"`
	Value        string `xml:"value"`
}

var (
	errVPCNotFound    = errors.New("ec2: vpc not found")
	errSubnetNotFound = errors.New("ec2: subnet not found")
	errDependency     = errors.New("ec2: dependency violation")
	errTagTarget      = errors.New("ec2: tag target not found")
)
