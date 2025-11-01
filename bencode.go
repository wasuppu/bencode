package bencode

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

var (
	ErrUnsupportedType = func(v any) error { return errorf("unsupported bencode type %T", v) }
	ErrMalformedString = errors.New("malformed string")
	ErrMismatchType    = errors.New("mismatch type")
	ErrWrongMapKey     = func(v any) error { return errorf("expected string as key of map, got %T", v) }
)

func errorf(msg string, args ...any) error {
	return fmt.Errorf(msg, args...)
}

func Unmarshal(reader io.Reader, v any) error {
	if reflect.TypeOf(v).Kind() != reflect.Ptr {
		return errorf("Attempt to unmarshal into a non-pointer")
	}
	r := bufio.NewReader(reader)
	decoded, err := decode(r)
	if err != nil {
		return err
	}
	return unmarshalValue(decoded, reflect.Indirect(reflect.ValueOf(v)))
}

func unmarshalValue(decoded any, v reflect.Value) (err error) {
	switch d := decoded.(type) {
	case string:
		switch v.Kind() {
		case reflect.String:
			if !v.CanSet() {
				x := ""
				v = reflect.ValueOf(&x).Elem()
			}
			v.SetString(d)
		case reflect.Interface:
			v.Set(reflect.ValueOf(d))
		default:
			err = ErrMismatchType
		}
	case int:
		switch v.Kind() {
		case reflect.Int:
			v.SetInt(int64(d))
		case reflect.Interface:
			v.Set(reflect.ValueOf(d))
		default:
			err = ErrMismatchType
		}
	case []any:
		if v.Kind() != reflect.Slice {
			return ErrMismatchType
		}
		l := reflect.MakeSlice(v.Type(), len(d), len(d))
		for i, e := range d {
			if err = unmarshalValue(e, reflect.Indirect(l.Index(i))); err != nil {
				return
			}
		}
		v.Set(l)
	case map[string]any:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			if !f.CanSet() {
				continue
			}
			key := t.Field(i).Tag.Get("bencode")
			if key == "" {
				key = strings.ToLower(t.Field(i).Name)
			}
			o := d[key]
			if o == nil {
				continue
			}
			if err = unmarshalValue(o, reflect.Indirect(f)); err != nil {
				return
			}
		}
	default:
		err = ErrUnsupportedType(d)
	}
	return
}

func decode(r *bufio.Reader) (any, error) {
	peeked, err := r.Peek(1)
	if err != nil {
		return nil, err
	}
	c := peeked[0]
	switch {
	case unicode.IsDigit(rune(c)):
		return decodeString(r)
	case c == 'i':
		return decodeInt(r)
	case c == 'l':
		return decodeList(r)
	case c == 'd':
		return decodeDict(r)
	default:
		return nil, ErrUnsupportedType(c)
	}
}

func decodeString(r *bufio.Reader) (string, error) {
	token, err := r.ReadString(':')
	if err != nil {
		return "", err
	}
	length, err := strconv.Atoi(token[:len(token)-1])
	if err != nil {
		return "", err
	}
	str := make([]byte, length)
	n, err := io.ReadFull(r, str)
	if err != nil {
		return "", err
	}

	if n != length {
		return "", ErrMalformedString
	}

	return string(str), nil
}

func decodeInt(r *bufio.Reader) (int, error) {
	token, err := r.ReadString('e')
	if err != nil {
		return -1, err
	}
	return strconv.Atoi(token[1 : len(token)-1])
}

func decodeList(r *bufio.Reader) ([]any, error) {
	r.ReadByte()
	l := make([]any, 0)
	for {
		c, err := r.Peek(1)
		if err != nil {
			return nil, err
		}
		if c[0] == 'e' {
			r.ReadByte()
			break
		}

		val, err := decode(r)
		if err != nil {
			return nil, err
		}
		l = append(l, val)
	}
	return l, nil
}

func decodeDict(r *bufio.Reader) (map[string]any, error) {
	r.ReadByte()
	dict := make(map[string]any)

	for {
		c, err := r.Peek(1)
		if err != nil {
			return nil, err
		}
		if c[0] == 'e' {
			r.ReadByte()
			break
		}

		key, err := decodeString(r)
		if err != nil {
			return nil, err
		}
		val, err := decode(r)
		if err != nil {
			return nil, err
		}
		dict[key] = val
	}
	return dict, nil
}

func Marshal(w io.Writer, s any) error {
	v := reflect.ValueOf(s)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}
	return marshalValue(w, v)
}

func marshalValue(w io.Writer, v reflect.Value) (err error) {
	kind := v.Kind()
	switch kind {
	case reflect.String:
		s := v.String()
		_, err = fmt.Fprintf(w, "%d:%s", len(s), s)
	case reflect.Int:
		_, err = fmt.Fprintf(w, "i%de", v.Int())
	case reflect.Struct:
		w.Write([]byte{'d'})
		t := v.Type()
		keys := make([]string, 0, v.NumField())
		m := make(map[string]reflect.Value)
		for i := 0; i < v.NumField(); i++ {
			f := v.Field(i)
			key := t.Field(i).Tag.Get("bencode")
			if key == "" {
				key = strings.ToLower(t.Field(i).Name)
			}
			keys = append(keys, key)
			m[key] = f
		}
		sort.Strings(keys)
		for _, key := range keys {
			if err = marshalValue(w, reflect.ValueOf(key)); err != nil {
				return
			}
			if err = marshalValue(w, m[key]); err != nil {
				return
			}
		}
		w.Write([]byte{'e'})
	case reflect.Slice:
		w.Write([]byte{'l'})
		for i := 0; i < v.Len(); i++ {
			if err = marshalValue(w, v.Index(i).Elem()); err != nil {
				return
			}
		}
		w.Write([]byte{'e'})
	case reflect.Map:
		key := v.Type().Key()
		if key.Kind() != reflect.String {
			return ErrWrongMapKey(v)
		}
		w.Write([]byte{'d'})
		m := make(map[string]reflect.Value)
		keys := v.MapKeys()
		ks := []string{}
		for _, key := range keys {
			ks = append(ks, key.String())
			m[key.String()] = v.MapIndex(key).Elem()
		}
		sort.Strings(ks)
		for _, k := range ks {
			err = marshalValue(w, reflect.ValueOf(k))
			if err != nil {
				return
			}
			err = marshalValue(w, m[k])
			if err != nil {
				return
			}
		}
		w.Write([]byte{'e'})
	default:
		err = ErrUnsupportedType(v)
	}
	return
}
