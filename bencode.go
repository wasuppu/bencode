package bencode

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"unicode"
)

var (
	ErrUnsupportedType = func(v any) error { return errorf("unsupported bencode type %T", v) }
	ErrMalformedString = errors.New("malformed string")
)

func errorf(msg string, args ...any) error {
	return fmt.Errorf(msg, args...)
}

type bencodeInfo struct {
	Pieces      string `bencode:"pieces"`
	PieceLength int    `bencode:"piece length"`
	Length      int    `bencode:"length"`
	Name        string `bencode:"name"`
}

func (info bencodeInfo) Hash() string {
	hash := sha1.New()
	m, err := StructToMap(info)
	if err != nil {
		panic(err)
	}
	encodedInfo, err := Encode(m)
	if err != nil {
		panic(err)
	}
	io.Copy(hash, encodedInfo)
	return string(hash.Sum(nil))
}

func (info bencodeInfo) PieceHashes() [][]byte {
	var hashes [][]byte
	for i := 0; i < len(info.Pieces); i += 20 {
		hashes = append(hashes, []byte(info.Pieces[i:i+20]))
	}
	return hashes
}

func StructToMap(st any) (map[string]any, error) {
	v := reflect.ValueOf(st)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, errorf("failed to convert struct to map")
	}

	m := make(map[string]any)
	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if !f.CanInterface() {
			continue
		}
		m[t.Field(i).Tag.Get("bencode")] = f.Interface()
	}
	return m, nil
}

type bencodeTorrent struct {
	Announce string      `bencode:"announce"`
	Info     bencodeInfo `bencode:"info"`
}

func GetTorrentInfo(filename string) (*bencodeTorrent, error) {
	decoded, err := Decode(filename)
	if err != nil {
		return nil, err
	}
	decodedMap := decoded.(map[string]any)
	infoMap := decodedMap["info"].(map[string]any)

	info := bencodeInfo{
		Pieces:      infoMap["pieces"].(string),
		PieceLength: infoMap["piece length"].(int),
		Length:      infoMap["length"].(int),
		Name:        infoMap["name"].(string),
	}

	bencodeTorrent := bencodeTorrent{
		Announce: decodedMap["announce"].(string),
		Info:     info,
	}
	return &bencodeTorrent, nil
}

func Decode(filename string) (any, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	decoder := bdecoder{reader}
	return decoder.decode()
}

type bdecoder struct {
	*bufio.Reader
}

func (b *bdecoder) decode() (any, error) {
	peeked, err := b.Peek(1)
	if err != nil {
		return nil, err
	}
	c := peeked[0]
	switch {
	case unicode.IsDigit(rune(c)):
		return b.decodeString()
	case c == 'i':
		return b.decodeInt()
	case c == 'l':
		return b.decodeList()
	case c == 'd':
		return b.decodeDict()
	default:
		return nil, ErrUnsupportedType(c)
	}
}

func (b *bdecoder) decodeString() (string, error) {
	token, err := b.ReadString(':')
	if err != nil {
		return "", err
	}
	length, err := strconv.Atoi(token[:len(token)-1])
	if err != nil {
		return "", err
	}
	str := make([]byte, length)
	n, err := b.Read(str)
	if err != nil {
		return "", err
	}

	if n != length {
		return "", ErrMalformedString
	}

	return string(str), nil
}

func (b *bdecoder) decodeInt() (int, error) {
	token, err := b.ReadString('e')
	if err != nil {
		return -1, err
	}
	return strconv.Atoi(token[1 : len(token)-1])
}

func (b *bdecoder) decodeList() ([]any, error) {
	b.ReadByte()
	l := make([]any, 0)
	for {
		c, err := b.Peek(1)
		if err != nil {
			return nil, err
		}
		if c[0] == 'e' {
			b.ReadByte()
			break
		}

		val, err := b.decode()
		if err != nil {
			return nil, err
		}
		l = append(l, val)
	}
	return l, nil
}

func (b *bdecoder) decodeDict() (map[string]any, error) {
	b.ReadByte()
	dict := make(map[string]any)

	for {
		c, err := b.Peek(1)
		if err != nil {
			return nil, err
		}
		if c[0] == 'e' {
			b.ReadByte()
			break
		}

		key, err := b.decodeString()
		if err != nil {
			return nil, err
		}
		val, err := b.decode()
		if err != nil {
			return nil, err
		}
		dict[key] = val
	}
	return dict, nil
}

func Encode(val any) (*bencoder, error) {
	buf := bytes.Buffer{}
	encoder := bencoder{&buf}
	err := encoder.encode(val)
	return &encoder, err
}

type bencoder struct {
	*bytes.Buffer
}

func (b *bencoder) encode(val any) error {
	switch v := val.(type) {
	case string:
		b.WriteString(fmt.Sprintf("%d:%s", len(v), v))
		return nil
	case int:
		b.WriteString(fmt.Sprintf("i%de", v))
		return nil
	case []any:
		b.WriteByte('l')
		for _, item := range v {
			b.encode(item)
		}
		b.WriteByte('e')
		return nil
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('d')
		for _, k := range keys {
			b.encode(k)
			b.encode(v[k])
		}
		b.WriteByte('e')
		return nil
	default:
		return ErrUnsupportedType(v)
	}
}
