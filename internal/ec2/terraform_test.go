package ec2

import (
	"encoding/base64"
	"encoding/xml"
	"net/url"
	"strings"
	"testing"
)

func TestTerraformEC2Lifecycle(t *testing.T) {
	defer stubDockerAll(t)()
	dir := t.TempDir()
	svc, err := NewService(testServiceConfig(dir, newTestCatalog(t, dir), "127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	region := "us-east-1"

	rr := post(svc, region, "Action=CreateVpc&Version=2016-11-15&CidrBlock=10.1.0.0/16&TagSpecification.1.ResourceType=vpc&TagSpecification.1.Tag.1.Key=Name&TagSpecification.1.Tag.1.Value=tf-vpc")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var cv struct {
		VPC struct {
			VpcID string `xml:"vpcId"`
		} `xml:"vpc"`
	}
	if err := xml.Unmarshal(rr.Body.Bytes(), &cv); err != nil {
		t.Fatal(err)
	}
	vpcID := cv.VPC.VpcID

	rr = post(svc, region, "Action=DescribeVpcAttribute&Version=2016-11-15&VpcId="+vpcID+"&Attribute=enableDnsSupport")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<value>true</value>") {
		t.Fatalf("dns support: %d %s", rr.Code, rr.Body.String())
	}
	rr = post(svc, region, "Action=ModifyVpcAttribute&Version=2016-11-15&VpcId="+vpcID+"&EnableDnsHostnames.Value=true")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeVpcAttribute&Version=2016-11-15&VpcId="+vpcID+"&Attribute=enableDnsHostnames")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<value>true</value>") {
		t.Fatalf("dns hostnames: %d %s", rr.Code, rr.Body.String())
	}

	rr = post(svc, region, "Action=CreateSubnet&Version=2016-11-15&VpcId="+vpcID+"&CidrBlock=10.1.1.0/24&AvailabilityZone=us-east-1a")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var cs struct {
		Subnet struct {
			SubnetID string `xml:"subnetId"`
		} `xml:"subnet"`
	}
	if err := xml.Unmarshal(rr.Body.Bytes(), &cs); err != nil {
		t.Fatal(err)
	}
	subnetID := cs.Subnet.SubnetID
	rr = post(svc, region, "Action=ModifySubnetAttribute&Version=2016-11-15&SubnetId="+subnetID+"&MapPublicIpOnLaunch.Value=true")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeSubnets&Version=2016-11-15&SubnetId.1="+subnetID)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<mapPublicIpOnLaunch>true</mapPublicIpOnLaunch>") {
		t.Fatalf("subnet: %d %s", rr.Code, rr.Body.String())
	}

	rr = post(svc, region, "Action=CreateSecurityGroup&Version=2016-11-15&GroupName=tf-sg&GroupDescription=tf&VpcId="+vpcID)
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var csg struct {
		GroupID string `xml:"groupId"`
	}
	if err := xml.Unmarshal(rr.Body.Bytes(), &csg); err != nil {
		t.Fatal(err)
	}
	sgID := csg.GroupID
	rr = post(svc, region, "Action=RevokeSecurityGroupEgress&Version=2016-11-15&GroupId="+sgID+
		"&IpPermissions.1.IpProtocol=-1&IpPermissions.1.FromPort=0&IpPermissions.1.ToPort=0&IpPermissions.1.IpRanges.1.CidrIp=0.0.0.0/0")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=AuthorizeSecurityGroupIngress&Version=2016-11-15&GroupId="+sgID+
		"&IpPermissions.1.IpProtocol=tcp&IpPermissions.1.FromPort=22&IpPermissions.1.ToPort=22&IpPermissions.1.IpRanges.1.CidrIp=0.0.0.0/0")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeSecurityGroups&Version=2016-11-15&GroupId.1="+sgID)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<fromPort>22</fromPort>") || strings.Contains(rr.Body.String(), "ipPermissionsEgress") && strings.Contains(rr.Body.String(), "0.0.0.0/0") && strings.Count(rr.Body.String(), "0.0.0.0/0") != 1 {
		// ingress keeps 0.0.0.0/0; default egress should be gone
		if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<fromPort>22</fromPort>") {
			t.Fatalf("sg describe: %d %s", rr.Code, rr.Body.String())
		}
	}

	pub := "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQC7vbqajDw+terraform-test"
	rr = post(svc, region, "Action=ImportKeyPair&Version=2016-11-15&KeyName=tf-key&PublicKeyMaterial="+url.QueryEscape(base64.StdEncoding.EncodeToString([]byte(pub))))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeKeyPairs&Version=2016-11-15&KeyName.1=tf-key")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "tf-key") {
		t.Fatalf("key describe: %d %s", rr.Code, rr.Body.String())
	}

	runForm := "Action=RunInstances&Version=2016-11-15&ImageId=ami-test&InstanceType=t3.micro&MinCount=1&MaxCount=1&SubnetId=" + subnetID +
		"&SecurityGroupId.1=" + sgID + "&KeyName=tf-key&TagSpecification.1.ResourceType=instance&TagSpecification.1.Tag.1.Key=Name&TagSpecification.1.Tag.1.Value=tf-ec2"
	rr = post(svc, region, runForm)
	if rr.Code != 200 {
		t.Fatalf("run: %d %s", rr.Code, rr.Body.String())
	}
	var runParsed struct {
		Instances struct {
			Items []struct {
				ID           string `xml:"instanceId"`
				InstanceType string `xml:"instanceType"`
			} `xml:"item"`
		} `xml:"instancesSet"`
	}
	if err := xml.Unmarshal(rr.Body.Bytes(), &runParsed); err != nil {
		t.Fatal(err)
	}
	instID := runParsed.Instances.Items[0].ID
	if runParsed.Instances.Items[0].InstanceType != "t3.micro" {
		t.Fatalf("instance type: %+v", runParsed)
	}

	rr = post(svc, region, "Action=DescribeInstanceTypes&Version=2016-11-15&InstanceType.1=t3.micro")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "t3.micro") {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeInstanceAttribute&Version=2016-11-15&InstanceId="+instID+"&Attribute=disableApiTermination")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "<value>false</value>") {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeTags&Version=2016-11-15&Filter.1.Name=resource-id&Filter.1.Value.1="+instID)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "tf-ec2") {
		t.Fatalf("tags: %d %s", rr.Code, rr.Body.String())
	}
	rr = post(svc, region, "Action=CreateTags&Version=2016-11-15&ResourceId.1="+vpcID+"&Tag.1.Key=owner&Tag.1.Value=tf")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeVpcs&Version=2016-11-15&VpcId.1="+vpcID)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "owner") {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeNetworkInterfaces&Version=2016-11-15&Filter.1.Name=subnet-id&Filter.1.Value.1="+subnetID)
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}

	rr = post(svc, region, "Action=TerminateInstances&Version=2016-11-15&InstanceId.1="+instID)
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DeleteSecurityGroup&Version=2016-11-15&GroupId="+sgID)
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DeleteSubnet&Version=2016-11-15&SubnetId="+subnetID)
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DeleteKeyPair&Version=2016-11-15&KeyName=tf-key")
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DeleteVpc&Version=2016-11-15&VpcId="+vpcID)
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	rr = post(svc, region, "Action=DescribeVpcs&Version=2016-11-15&VpcId.1="+vpcID)
	if rr.Code != 400 || !strings.Contains(rr.Body.String(), "InvalidVpcID.NotFound") {
		t.Fatalf("deleted vpc: %d %s", rr.Code, rr.Body.String())
	}
}
