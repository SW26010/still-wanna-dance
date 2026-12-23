package annual2026

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"strings"
)

// Keep the letter a surprise in the source tree and browser bundle. This is
// reversible packaging, not access control. Only opening the letter decodes it.
// UTF-8 paragraphs (including greeting and signature), blank line separators,
// gzip without a filename, then standard base64.
const envelope = `H4sIAAAAAAACCkWRvXLaUBCF+/sUegRbRTLp/QYpXJNMJh1dehFkWyAJhcQJsRDgIYEANpI8EHyFfniZ/blUvI
JHwh7P7Gz17e45Z0G6PPwO+a2K1kK8Pz/TMDPQ62LRw8JSRV/Z00PmQH4JyQgLC3d3kHx7JpMNSJd+RyANkAsM
HS467Js8s3HrCUg7+htM1u8osA6Zg3LKAwOki3H3w5fPIA31GPGfn2WlbU7b6n9Mg4mgyANp0HKyb+Y8TcuBzM
C//zDcsG/SdUROQwgVj1U8psCg3nx/s9AqPVdbkCmZHvsmZDeQrV+waiXkLuQ7vp5VcLkrsNGzX5iWQUGLBhPt
vFav185q9Y+fNPW4UtawtNSZY7gRgqwuByP2zf1giFIeO5kjFY+PEkUZR34L6b0K59UhClplSr+W1JmpXZ99E9
szbPeFIHNXEaqZQx6A3II0OL7C2MO49MCNO2X3BDkNTpf8NYFteDzyKqu5pOZFJQvSe/1Ef1sGfelC5h+yhhD4
w+KHFdktoZ9UvzjVKbD0U+pNNFotuB8+ARxE0cIAAgAA`

// AllowsLetter uses one source at a time. A play and its video requests
// can describe the same dance, so the two counts are never added together.
func (r Report) AllowsLetter() bool {
	return r.SWD != nil && r.SWD.Count >= minimumRecords || r.Music != nil && r.Music.Count >= minimumRecords
}

func Letter() ([]string, error) {
	packed, err := base64.StdEncoding.DecodeString(envelope)
	if err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	plain, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	return strings.Split(string(plain), "\n\n"), nil
}
