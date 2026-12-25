package s3buckets

import (
	"testing"
)

func TestListObjectsDelimiterAndPaging(t *testing.T) {
	m := NewManager(t.TempDir())
	if err := m.CreateBucket(testReg, "list-buck"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"a.txt", "dir/nested.txt", "dir/other.txt", "z.txt"} {
		if err := m.PutObject(testReg, "list-buck", key, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}

	flat, trunc, next, err := m.ListObjectsV2(testReg, "list-buck", "", 1000, "")
	if err != nil {
		t.Fatal(err)
	}
	if trunc || next != "" || len(flat) != 4 {
		t.Fatalf("flat list: trunc=%v next=%q n=%d", trunc, next, len(flat))
	}

	grouped, err := m.ListObjects(testReg, "list-buck", ListObjectsInput{Delimiter: "/", MaxKeys: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if grouped.IsTruncated {
		t.Fatal("unexpected truncation")
	}
	if len(grouped.Objects) != 2 || grouped.Objects[0].Key != "a.txt" || grouped.Objects[1].Key != "z.txt" {
		t.Fatalf("contents %+v", grouped.Objects)
	}
	if len(grouped.CommonPrefixes) != 1 || grouped.CommonPrefixes[0] != "dir/" {
		t.Fatalf("prefixes %+v", grouped.CommonPrefixes)
	}

	page, err := m.ListObjects(testReg, "list-buck", ListObjectsInput{Delimiter: "/", MaxKeys: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !page.IsTruncated || page.NextContinuationToken != "2" || page.NextMarker != "dir/" {
		t.Fatalf("page1: %+v", page)
	}
	if len(page.Objects) != 1 || page.Objects[0].Key != "a.txt" || len(page.CommonPrefixes) != 1 {
		t.Fatalf("page1 entries %+v %+v", page.Objects, page.CommonPrefixes)
	}

	page2, err := m.ListObjects(testReg, "list-buck", ListObjectsInput{Delimiter: "/", MaxKeys: 2, ContinuationToken: page.NextContinuationToken})
	if err != nil {
		t.Fatal(err)
	}
	if page2.IsTruncated || len(page2.Objects) != 1 || page2.Objects[0].Key != "z.txt" {
		t.Fatalf("page2: %+v", page2)
	}

	after, err := m.ListObjects(testReg, "list-buck", ListObjectsInput{Delimiter: "/", StartAfter: "a.txt", MaxKeys: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Objects) != 1 || after.Objects[0].Key != "z.txt" || len(after.CommonPrefixes) != 1 {
		t.Fatalf("start-after: %+v", after)
	}

	pref, err := m.ListObjects(testReg, "list-buck", ListObjectsInput{Prefix: "dir/", Delimiter: "/", MaxKeys: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(pref.CommonPrefixes) != 0 || len(pref.Objects) != 2 {
		t.Fatalf("prefix dir/: %+v", pref)
	}
}

func TestListBucketsInRegion(t *testing.T) {
	m := NewManager(t.TempDir())
	if err := m.CreateBucket(testReg, "alpha-buck"); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateBucket(testReg, "beta-buck"); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateBucket("us-west-2", "west-buck"); err != nil {
		t.Fatal(err)
	}
	got, err := m.ListBucketsInRegion(testReg, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "alpha-buck" || got[1].Name != "beta-buck" {
		t.Fatalf("region list %+v", got)
	}
	got, err = m.ListBucketsInRegion(testReg, "al")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "alpha-buck" {
		t.Fatalf("prefix list %+v", got)
	}
}

func TestAWSURLEncode(t *testing.T) {
	if got := awsURLEncode("dir/"); got != "dir%2F" {
		t.Fatalf("slash: %q", got)
	}
	if got := awsURLEncode("file(1).txt"); got != "file%281%29.txt" {
		t.Fatalf("parens: %q", got)
	}
}
