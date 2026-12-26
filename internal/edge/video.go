package edge

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/fmp4/seekablebuffer"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/pion/rtp"

	"github.com/K0I05/signalsmesh/internal/video"
)

const (
	videoClock    = 90000 // the clock of H.264 and H.265 over RTP
	fragmentTime  = videoClock / 4
	maxVideoQueue = 64 // fragments that wait for the server
)

// startVideo streams a camera to the server until nobody watches, unless
// it does already.
func (a *Agent) startVideo(ctx context.Context, c *cameraState) {
	if c.dev.link == nil {
		return
	}
	c.asked.Store(true)
	if !c.live.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer func() {
			c.live.Store(false)
			if c.asked.Load() && ctx.Err() == nil { // someone came while it was ending
				a.startVideo(ctx, c)
			}
		}()
		c.asked.Store(false)
		b := make([]byte, 8)
		rand.Read(b)
		session := hex.EncodeToString(b)
		a.log.Info("live video starts", "device", c.dev.Name)
		err := a.streamVideo(ctx, c, session)
		if err == nil || ctx.Err() != nil {
			a.log.Info("live video ends", "device", c.dev.Name)
			return
		}
		c.dev.link.forget()
		a.log.Warn("no live video", "device", c.dev.Name, "err", err)
		a.postVideo(ctx, c, session, "", video.Append(nil, video.Failure, []byte(err.Error())))
	}()
}

// postVideo sends a message and says whether anybody still watches.
func (a *Agent) postVideo(ctx context.Context, c *cameraState, session, codecs string, message []byte) (bool, error) {
	q := url.Values{"session": {session}, "codecs": {codecs}}
	status, answer, err := a.post(ctx, "/api/v1/device/video?"+q.Encode(), c.dev.Token, message)
	if err != nil {
		return false, err
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("the server refused the video: %s", answer)
	}
	var out struct {
		Watching bool `json:"watching"`
	}
	json.Unmarshal([]byte(answer), &out)
	return out.Watching, nil
}

// streamVideo reads the camera's stream over RTSP and passes it on. It
// returns nil when nobody watches any more.
func (a *Agent) streamVideo(ctx context.Context, c *cameraState, session string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	address, err := c.dev.link.streamAddress(ctx)
	if err != nil {
		return err
	}
	u, err := base.ParseURL(address)
	if err != nil {
		return errors.New("the camera gave a bad address for its video")
	}
	if c.dev.Username != "" {
		u.User = url.UserPassword(c.dev.Username, c.dev.Password)
	}
	// TCP gets through firewalls and loses nothing on the way.
	tcp, host := gortsplib.ProtocolTCP, u.Hostname()
	client := &gortsplib.Client{Scheme: u.Scheme, Host: u.Host, Protocol: &tcp, UserAgent: "smedge",
		TLSConfig: &tls.Config{InsecureSkipVerify: c.dev.SkipTLSVerify, ServerName: host},
		DialContext: func(ctx context.Context, network, to string) (net.Conn, error) {
			if h, _, _ := net.SplitHostPort(to); h != host { // after a redirect; the sign-in stays here
				return nil, errors.New("the camera sends to another address for its video")
			}
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, to)
		}}
	if err := client.Start(); err != nil {
		return err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, client.Close)
	defer stop()
	desc, _, err := client.Describe(u)
	if err != nil {
		return rtspError(err)
	}
	queue := make(chan fragment, maxVideoQueue)
	broken := make(chan error, 1)
	fail := func(err error) {
		select {
		case broken <- err:
		default:
		}
	}
	f := &fragments{queue: queue}
	media, onPacket, err := f.reader(client, desc, fail)
	if err != nil {
		return err
	}
	if _, err := client.Setup(desc.BaseURL, media, 0, 0); err != nil {
		return rtspError(err)
	}
	client.OnPacketRTP(media, media.Formats[0], onPacket)
	if _, err := client.Play(nil); err != nil {
		return rtspError(err)
	}
	go func() { fail(rtspError(client.Wait())) }()

	first := time.NewTimer(15 * time.Second)
	defer first.Stop()
	var last time.Time // when the server last took something
	for {
		var next fragment
		select {
		case err := <-broken:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-first.C:
			return errors.New("the camera sends no picture that video can start with")
		case next = <-queue:
			first.Stop()
		}
		message := video.Append(nil, next.kind, next.data)
		for more := true; more && len(message) < video.MaxMessage/4; { // what came in meanwhile
			select {
			case n := <-queue:
				message = video.Append(message, n.kind, n.data)
			default:
				more = false
			}
		}
		if last.IsZero() {
			last = time.Now()
		}
		for {
			watching, err := a.postVideo(ctx, c, session, f.codecs, message)
			if err == nil && !watching {
				return nil
			}
			if err == nil {
				last = time.Now()
				c.asked.Store(false) // they are being served
				break
			}
			if time.Since(last) > 5*time.Second || strings.HasPrefix(err.Error(), "the server refused") {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
}

func rtspError(err error) error {
	if err == nil {
		return errors.New("the camera ended the video")
	}
	if s := err.Error(); strings.Contains(s, "401") || strings.Contains(s, "authentication") {
		return errors.New("the camera refused the username and password for its video")
	}
	return fmt.Errorf("the camera's video: %w", err)
}

// fragment is a piece of video ready to send.
type fragment struct {
	kind byte
	data []byte
}

// fragments turns pictures from a camera into fragmented MP4.
type fragments struct {
	queue  chan fragment
	codecs string
	track  fmp4.InitTrack

	dts     func(au [][]byte, pts int64) (int64, error)
	started bool
	zero    int64 // time of the first picture
	number  uint32

	held     *fmp4.Sample // the last picture, until the next one tells how long it lasts
	heldAt   int64
	samples  []*fmp4.Sample
	from     int64
	skipping bool // until a whole picture, after the queue was full
}

// reader finds the video in what the camera offers, and returns what to do
// with its packets.
func (f *fragments) reader(client *gortsplib.Client, desc *description.Session, fail func(error)) (*description.Media, gortsplib.OnPacketRTPFunc, error) {
	var h4 *format.H264
	if media := desc.FindFormat(&h4); media != nil {
		dec, err := h4.CreateDecoder()
		if err != nil {
			return nil, nil, err
		}
		sps, pps := h4.SafeParams()
		media = &description.Media{Type: media.Type, Control: media.Control, Profile: media.Profile, Formats: []format.Format{h4}}
		return media, func(pkt *rtp.Packet) {
			pts, ok := client.PacketPTS(media, pkt)
			au, err := dec.Decode(pkt)
			if !ok || err != nil { // incomplete, mostly
				return
			}
			s, p := sps, pps
			var pictures [][]byte
			for _, nalu := range au {
				switch h264.NALUType(nalu[0] & 0x1f) {
				case h264.NALUTypeSPS:
					s = nalu
				case h264.NALUTypePPS:
					p = nalu
				case h264.NALUTypeAccessUnitDelimiter:
				default:
					pictures = append(pictures, nalu)
				}
			}
			if len(pictures) == 0 {
				sps, pps = s, p
				return
			}
			key := h264.IsRandomAccess(au)
			if (!bytes.Equal(s, sps) || !bytes.Equal(p, pps)) && f.started {
				fail(errors.New("the camera changed its picture; starting anew"))
				return
			}
			sps, pps = s, p
			if !f.started && key && len(sps) >= 4 && len(pps) > 0 {
				f.dts = h264.NewDTSExtractor().Extract
				if err := f.start(fmt.Sprintf("avc1.%02x%02x%02x", sps[1], sps[2], sps[3]), &codecs.H264{SPS: sps, PPS: pps}); err != nil {
					fail(err)
					return
				}
			}
			// The time of decoding needs the SPS that starts a key frame.
			full := pictures
			if key {
				full = append([][]byte{sps, pps}, pictures...)
			}
			f.add(full, pictures, pts, key, func(s *fmp4.Sample, offset int32) error { return s.FillH264(offset, pictures) })
		}, nil
	}
	var h5 *format.H265
	media := desc.FindFormat(&h5)
	if media == nil {
		return nil, nil, errors.New("the camera's stream is neither H.264 nor H.265")
	}
	dec, err := h5.CreateDecoder()
	if err != nil {
		return nil, nil, err
	}
	vps, sps, pps := h5.SafeParams()
	media = &description.Media{Type: media.Type, Control: media.Control, Profile: media.Profile, Formats: []format.Format{h5}}
	return media, func(pkt *rtp.Packet) {
		pts, ok := client.PacketPTS(media, pkt)
		au, err := dec.Decode(pkt)
		if !ok || err != nil {
			return
		}
		v, s, p := vps, sps, pps
		var pictures [][]byte
		for _, nalu := range au {
			switch h265.NALUType((nalu[0] >> 1) & 0x3f) {
			case h265.NALUType_VPS_NUT:
				v = nalu
			case h265.NALUType_SPS_NUT:
				s = nalu
			case h265.NALUType_PPS_NUT:
				p = nalu
			case h265.NALUType_AUD_NUT:
			default:
				pictures = append(pictures, nalu)
			}
		}
		if len(pictures) == 0 {
			vps, sps, pps = v, s, p
			return
		}
		key := h265.IsRandomAccess(au)
		if (!bytes.Equal(v, vps) || !bytes.Equal(s, sps) || !bytes.Equal(p, pps)) && f.started {
			fail(errors.New("the camera changed its picture; starting anew"))
			return
		}
		vps, sps, pps = v, s, p
		if !f.started && key && len(vps) > 0 && len(sps) > 0 && len(pps) > 0 {
			name, err := hevcCodec(sps)
			if err == nil {
				f.dts = h265.NewDTSExtractor().Extract
				err = f.start(name, &codecs.H265{VPS: vps, SPS: sps, PPS: pps})
			}
			if err != nil {
				fail(err)
				return
			}
		}
		full := pictures
		if key {
			full = append([][]byte{vps, sps, pps}, pictures...)
		}
		f.add(full, pictures, pts, key, func(s *fmp4.Sample, offset int32) error { return s.FillH265(offset, pictures) })
	}, nil
}

// hevcCodec names an H.265 encoding as browsers know it (ISO/IEC 14496-15, annex E).
func hevcCodec(sps []byte) (string, error) {
	var s h265.SPS
	if err := s.Unmarshal(sps); err != nil {
		return "", fmt.Errorf("the camera's H.265 can't be read: %w", err)
	}
	p := s.ProfileTierLevel
	var compatible uint32
	for i, on := range p.GeneralProfileCompatibilityFlag {
		if on {
			compatible |= 1 << i
		}
	}
	tier := "L"
	if p.GeneralTierFlag == 1 {
		tier = "H"
	}
	space := ""
	if p.GeneralProfileSpace > 0 {
		space = string(rune('A' + p.GeneralProfileSpace - 1))
	}
	out := fmt.Sprintf("hvc1.%s%d.%X.%s%d", space, p.GeneralProfileIdc, compatible, tier, p.GeneralLevelIdc)
	var flags byte
	for i, on := range []bool{p.GeneralProgressiveSourceFlag, p.GeneralInterlacedSourceFlag, p.GeneralNonPackedConstraintFlag, p.GeneralFrameOnlyConstraintFlag} {
		if on {
			flags |= 0x80 >> i
		}
	}
	if flags != 0 {
		out += fmt.Sprintf(".%X", flags)
	}
	return out, nil
}

// start sends what the video begins with.
func (f *fragments) start(name string, codec codecs.Codec) error {
	f.track = fmp4.InitTrack{ID: 1, TimeScale: videoClock, Codec: codec}
	var buf seekablebuffer.Buffer
	if err := (fmp4.Init{Tracks: []*fmp4.InitTrack{&f.track}}).Marshal(&buf); err != nil {
		return fmt.Errorf("the camera's video can't be read: %w", err)
	}
	f.codecs = name
	f.started = true
	f.queue <- fragment{video.Init, bytes.Clone(buf.Bytes())}
	return nil
}

// add takes the next picture.
func (f *fragments) add(full, pictures [][]byte, pts int64, key bool, fill func(*fmp4.Sample, int32) error) {
	if !f.started || len(pictures) == 0 {
		return
	}
	dts, err := f.dts(full, pts)
	if err != nil {
		return // no whole picture yet
	}
	if f.held == nil {
		f.zero = dts
	}
	dts -= f.zero
	pts -= f.zero
	s := &fmp4.Sample{IsNonSyncSample: !key}
	if fill(s, int32(pts-dts)) != nil {
		return
	}
	if f.held != nil {
		if dts <= f.heldAt {
			return
		}
		f.held.Duration = uint32(dts - f.heldAt)
		if len(f.samples) == 0 {
			f.from = f.heldAt
		}
		f.samples = append(f.samples, f.held)
		if key || dts-f.from >= fragmentTime {
			f.cut()
		}
	}
	f.held, f.heldAt = s, dts
}

// cut puts the pictures so far in a fragment.
func (f *fragments) cut() {
	samples := f.samples
	f.samples = nil
	key := !samples[0].IsNonSyncSample
	if f.skipping && !key {
		return
	}
	f.number++
	var buf seekablebuffer.Buffer
	part := fmp4.Part{SequenceNumber: f.number, Tracks: []*fmp4.PartTrack{{ID: 1, BaseTime: uint64(f.from), Samples: samples}}}
	if part.Marshal(&buf) != nil {
		return
	}
	kind := byte(video.Fragment)
	if key {
		kind = video.KeyFrame
	}
	select {
	case f.queue <- fragment{kind, bytes.Clone(buf.Bytes())}:
		f.skipping = false
	default: // the way to the server is too slow; go on with the next whole picture
		f.skipping = true
	}
}
