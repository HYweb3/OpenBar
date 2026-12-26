package market

// AShareSource selects the provider for mainland stocks and indices only.
type AShareSource string

const (
	AShareAuto      AShareSource = ""
	AShareEastmoney AShareSource = "eastmoney"
	AShareTencent   AShareSource = "tencent"
	AShareTDX       AShareSource = "tdx"
)

func (s AShareSource) Normalized() AShareSource {
	switch s {
	case AShareEastmoney, AShareTencent, AShareTDX:
		return s
	}
	return AShareAuto
}

// Label returns a translation key for the source picker.
func (s AShareSource) Label() string {
	switch s.Normalized() {
	case AShareEastmoney:
		return "东方财富"
	case AShareTencent:
		return "腾讯行情"
	case AShareTDX:
		return "通达信"
	}
	return "自动"
}

func IsAShare(id string) bool {
	in, ok := InstrumentOf(id)
	return ok && IsEastmoney(id) && in.Loc == shanghai
}
