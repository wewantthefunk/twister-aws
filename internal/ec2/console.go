package ec2

import "sort"

// ConsoleInstance is a management-console view of an emulated instance.
// User-data is omitted because it can contain bootstrap secrets.
type ConsoleInstance struct {
	ID               string            `json:"id"`
	Region           string            `json:"region"`
	AMI              string            `json:"ami"`
	InstanceType     string            `json:"instanceType,omitempty"`
	KeyName          string            `json:"keyName,omitempty"`
	VpcID            string            `json:"vpcId,omitempty"`
	SubnetID         string            `json:"subnetId"`
	SecurityGroupIDs []string          `json:"securityGroupIds,omitempty"`
	State            string            `json:"state"`
	PrivateIPAddress string            `json:"privateIpAddress,omitempty"`
	PublicIPAddress  string            `json:"publicIpAddress,omitempty"`
	LaunchTime       string            `json:"launchTime,omitempty"`
	Tags             map[string]string `json:"tags,omitempty"`
}

// ConsoleVPC is a management-console view of a VPC.
type ConsoleVPC struct {
	ID        string            `json:"id"`
	Region    string            `json:"region"`
	CidrBlock string            `json:"cidrBlock"`
	Tags      map[string]string `json:"tags,omitempty"`
}

// ConsoleSubnet is a management-console view of a subnet.
type ConsoleSubnet struct {
	ID        string            `json:"id"`
	Region    string            `json:"region"`
	VpcID     string            `json:"vpcId"`
	CidrBlock string            `json:"cidrBlock"`
	Tags      map[string]string `json:"tags,omitempty"`
}

// ConsoleSecurityGroup is a management-console view of a security group.
type ConsoleSecurityGroup struct {
	ID          string            `json:"id"`
	Region      string            `json:"region"`
	VpcID       string            `json:"vpcId"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Tags        map[string]string `json:"tags,omitempty"`
}

// ConsoleKeyPair is key-pair metadata. Private key material is never stored or returned.
type ConsoleKeyPair struct {
	Region      string            `json:"region"`
	Name        string            `json:"name"`
	KeyPairID   string            `json:"keyPairId"`
	Fingerprint string            `json:"fingerprint"`
	Tags        map[string]string `json:"tags,omitempty"`
}

// ConsoleSnapshot is the EC2 inventory shown in the management console.
type ConsoleSnapshot struct {
	Instances      []ConsoleInstance      `json:"instances"`
	VPCs           []ConsoleVPC           `json:"vpcs"`
	Subnets        []ConsoleSubnet        `json:"subnets"`
	SecurityGroups []ConsoleSecurityGroup `json:"securityGroups"`
	KeyPairs       []ConsoleKeyPair       `json:"keyPairs"`
}

// ConsoleSnapshot returns a copy of EC2 inventory for the management console.
func (s *Service) ConsoleSnapshot() ConsoleSnapshot {
	out := ConsoleSnapshot{
		Instances:      []ConsoleInstance{},
		VPCs:           []ConsoleVPC{},
		Subnets:        []ConsoleSubnet{},
		SecurityGroups: []ConsoleSecurityGroup{},
		KeyPairs:       []ConsoleKeyPair{},
	}
	if s == nil || s.store == nil {
		return out
	}
	st := s.store.Snapshot()
	for _, inst := range st.Instances {
		out.Instances = append(out.Instances, ConsoleInstance{
			ID:               inst.ID,
			Region:           inst.Region,
			AMI:              inst.AMI,
			InstanceType:     inst.InstanceType,
			KeyName:          inst.KeyName,
			VpcID:            inst.VpcID,
			SubnetID:         inst.SubnetID,
			SecurityGroupIDs: append([]string(nil), inst.SecurityGroupIDs...),
			State:            inst.State,
			PrivateIPAddress: inst.PrivateIPAddress,
			PublicIPAddress:  inst.PublicIPAddress,
			LaunchTime:       inst.LaunchTime,
			Tags:             inst.Tags,
		})
	}
	for _, v := range st.VPCs {
		out.VPCs = append(out.VPCs, ConsoleVPC{ID: v.ID, Region: v.Region, CidrBlock: v.CidrBlock, Tags: v.Tags})
	}
	for _, sn := range st.Subnets {
		out.Subnets = append(out.Subnets, ConsoleSubnet{ID: sn.ID, Region: sn.Region, VpcID: sn.VpcID, CidrBlock: sn.CidrBlock, Tags: sn.Tags})
	}
	for _, sg := range st.SecurityGroups {
		out.SecurityGroups = append(out.SecurityGroups, ConsoleSecurityGroup{
			ID: sg.ID, Region: sg.Region, VpcID: sg.VpcID, Name: sg.Name, Description: sg.Description, Tags: sg.Tags,
		})
	}
	for _, kp := range st.KeyPairs {
		out.KeyPairs = append(out.KeyPairs, ConsoleKeyPair{
			Region: kp.Region, Name: kp.Name, KeyPairID: kp.KeyPairID, Fingerprint: kp.Fingerprint, Tags: kp.Tags,
		})
	}
	sort.Slice(out.Instances, func(i, j int) bool { return out.Instances[i].ID < out.Instances[j].ID })
	sort.Slice(out.VPCs, func(i, j int) bool { return out.VPCs[i].ID < out.VPCs[j].ID })
	sort.Slice(out.Subnets, func(i, j int) bool { return out.Subnets[i].ID < out.Subnets[j].ID })
	sort.Slice(out.SecurityGroups, func(i, j int) bool { return out.SecurityGroups[i].ID < out.SecurityGroups[j].ID })
	sort.Slice(out.KeyPairs, func(i, j int) bool {
		if out.KeyPairs[i].Region != out.KeyPairs[j].Region {
			return out.KeyPairs[i].Region < out.KeyPairs[j].Region
		}
		return out.KeyPairs[i].Name < out.KeyPairs[j].Name
	})
	return out
}
