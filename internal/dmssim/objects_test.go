package dmssim

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"
)

// The objects of NTCIP 1203 version 1 (its MIB in the edition of August
// 2000): name, place under NEMA's node, and whether it can be written.
// Those without .0 at the end are columns of tables.
var version1 = []struct {
	name, oid string
	write     bool
}{
	{"dmsSignAccess", "4.2.3.1.1.0", false},
	{"dmsSignType", "4.2.3.1.2.0", false},
	{"dmsSignHeight", "4.2.3.1.3.0", false},
	{"dmsSignWidth", "4.2.3.1.4.0", false},
	{"dmsHorizontalBorder", "4.2.3.1.5.0", false},
	{"dmsVerticalBorder", "4.2.3.1.6.0", false},
	{"dmsLegend", "4.2.3.1.7.0", false},
	{"dmsBeaconType", "4.2.3.1.8.0", false},
	{"dmsSignTechnology", "4.2.3.1.9.0", false},
	{"vmsCharacterHeightPixels", "4.2.3.2.1.0", false},
	{"vmsCharacterWidthPixels", "4.2.3.2.2.0", false},
	{"vmsSignHeightPixels", "4.2.3.2.3.0", false},
	{"vmsSignWidthPixels", "4.2.3.2.4.0", false},
	{"vmsHorizontalPitch", "4.2.3.2.5.0", false},
	{"vmsVerticalPitch", "4.2.3.2.6.0", false},
	{"numFonts", "4.2.3.3.1.0", false},
	{"fontIndex", "4.2.3.3.2.1.1", false},
	{"fontNumber", "4.2.3.3.2.1.2", true},
	{"fontName", "4.2.3.3.2.1.3", true},
	{"fontHeight", "4.2.3.3.2.1.4", true},
	{"fontCharSpacing", "4.2.3.3.2.1.5", true},
	{"fontLineSpacing", "4.2.3.3.2.1.6", true},
	{"fontVersionID", "4.2.3.3.2.1.7", false},
	{"maxFontCharacters", "4.2.3.3.3.0", false},
	{"characterNumber", "4.2.3.3.4.1.1", false},
	{"characterWidth", "4.2.3.3.4.1.2", true},
	{"characterBitmap", "4.2.3.3.4.1.3", true},
	{"defaultBackgroundColor", "4.2.3.4.1.0", true},
	{"defaultForegroundColor", "4.2.3.4.2.0", true},
	{"defaultFlashOn", "4.2.3.4.3.0", true},
	{"defaultFlashOff", "4.2.3.4.4.0", true},
	{"defaultFont", "4.2.3.4.5.0", true},
	{"defaultJustificationLine", "4.2.3.4.6.0", true},
	{"defaultJustificationPage", "4.2.3.4.7.0", true},
	{"defaultPageOnTime", "4.2.3.4.8.0", true},
	{"defaultPageOffTime", "4.2.3.4.9.0", true},
	{"defaultCharacterSet", "4.2.3.4.10.0", true},
	{"dmsNumPermanentMsg", "4.2.3.5.1.0", false},
	{"dmsNumChangeableMsg", "4.2.3.5.2.0", false},
	{"dmsMaxChangeableMsg", "4.2.3.5.3.0", false},
	{"dmsFreeChangeableMemory", "4.2.3.5.4.0", false},
	{"dmsNumVolatileMsg", "4.2.3.5.5.0", false},
	{"dmsMaxVolatileMsg", "4.2.3.5.6.0", false},
	{"dmsFreeVolatileMemory", "4.2.3.5.7.0", false},
	{"dmsMessageMemoryType", "4.2.3.5.8.1.1", false},
	{"dmsMessageNumber", "4.2.3.5.8.1.2", false},
	{"dmsMessageMultiString", "4.2.3.5.8.1.3", true},
	{"dmsMessageOwner", "4.2.3.5.8.1.4", true},
	{"dmsMessageCRC", "4.2.3.5.8.1.5", false},
	{"dmsMessageBeacon", "4.2.3.5.8.1.6", true},
	{"dmsMessagePixelService", "4.2.3.5.8.1.7", true},
	{"dmsMessageRunTimePriority", "4.2.3.5.8.1.8", true},
	{"dmsMessageStatus", "4.2.3.5.8.1.9", true},
	{"dmsValidateMessageError", "4.2.3.5.9.0", false},
	{"dmsControlMode", "4.2.3.6.1.0", true},
	{"dmsSWReset", "4.2.3.6.2.0", true},
	{"dmsActivateMessage", "4.2.3.6.3.0", true},
	{"dmsMessageTimeRemaining", "4.2.3.6.4.0", true},
	{"dmsMsgTableSource", "4.2.3.6.5.0", false},
	{"dmsMsgRequesterID", "4.2.3.6.6.0", false},
	{"dmsMsgSourceMode", "4.2.3.6.7.0", false},
	{"dmsShortPowerRecoveryMessage", "4.2.3.6.8.0", true},
	{"dmsLongPowerRecoveryMessage", "4.2.3.6.9.0", true},
	{"dmsShortPowerLossTime", "4.2.3.6.10.0", true},
	{"dmsResetMessage", "4.2.3.6.11.0", true},
	{"dmsCommunicationsLossMessage", "4.2.3.6.12.0", true},
	{"dmsTimeCommLoss", "4.2.3.6.13.0", true},
	{"dmsPowerLossMessage", "4.2.3.6.14.0", true},
	{"dmsEndDurationMessage", "4.2.3.6.15.0", true},
	{"dmsMemoryMgmt", "4.2.3.6.16.0", true},
	{"dmsActivateMsgError", "4.2.3.6.17.0", false},
	{"dmsMultiSyntaxError", "4.2.3.6.18.0", false},
	{"dmsMultiSyntaxErrorPosition", "4.2.3.6.19.0", false},
	{"dmsMultiOtherErrorDescription", "4.2.3.6.20.0", true},
	{"vmsPixelServiceDuration", "4.2.3.6.21.0", true},
	{"vmsPixelServiceFrequency", "4.2.3.6.22.0", true},
	{"vmsPixelServiceTime", "4.2.3.6.23.0", true},
	{"dmsIllumControl", "4.2.3.7.1.0", true},
	{"dmsIllumMaxPhotocellLevel", "4.2.3.7.2.0", false},
	{"dmsIllumPhotocellLevelStatus", "4.2.3.7.3.0", false},
	{"dmsIllumNumBrightLevels", "4.2.3.7.4.0", false},
	{"dmsIllumBrightLevelStatus", "4.2.3.7.5.0", false},
	{"dmsIllumManLevel", "4.2.3.7.6.0", true},
	{"dmsIllumBrightnessValues", "4.2.3.7.7.0", true},
	{"dmsIllumBrightnessValuesError", "4.2.3.7.8.0", false},
	{"dmsIllumLightOutputStatus", "4.2.3.7.9.0", false},
	{"numActionTableEntries", "4.2.3.8.1.0", false},
	{"dmsActionIndex", "4.2.3.8.2.1.1", false},
	{"dmsActionMsgCode", "4.2.3.8.2.1.2", true},
	{"maxAuxIODigital", "2.1.1.1.0", false},
	{"maxAuxIOAnalog", "2.1.1.2.0", false},
	{"auxIOPortType", "2.1.1.3.1.1", false},
	{"auxIOPortNumber", "2.1.1.3.1.2", false},
	{"auxIODescription", "2.1.1.3.1.3", true},
	{"auxIOResolution", "2.1.1.3.1.4", true},
	{"auxIOValue", "2.1.1.3.1.5", true},
	{"auxIOPortDirection", "2.1.1.3.1.6", true},
	{"statMultiFieldRows", "4.2.3.9.1.0", false},
	{"statMultiFieldIndex", "4.2.3.9.2.1.1", false},
	{"statMultiFieldCode", "4.2.3.9.2.1.2", false},
	{"statMultiCurrentFieldValue", "4.2.3.9.2.1.3", false},
	{"dmsCurrentSpeed", "4.2.3.9.3.0", false},
	{"dmsCurrentSpeedLimit", "4.2.3.9.4.0", true},
	{"watchdogFailureCount", "4.2.3.9.5.0", false},
	{"dmsStatDoorOpen", "4.2.3.9.6.0", false},
	{"shortErrorStatus", "4.2.3.9.7.1.0", false},
	{"pixelFailureTableNumRows", "4.2.3.9.7.2.0", false},
	{"pixelFailureDetectionType", "4.2.3.9.7.3.1.1", false},
	{"pixelFailureIndex", "4.2.3.9.7.3.1.2", false},
	{"pixelFailureXLocation", "4.2.3.9.7.3.1.3", false},
	{"pixelFailureYLocation", "4.2.3.9.7.3.1.4", false},
	{"pixelFailureStatus", "4.2.3.9.7.3.1.5", false},
	{"pixelTestActivation", "4.2.3.9.7.4.0", true},
	{"lampFailureStuckOn", "4.2.3.9.7.5.0", false},
	{"lampFailureStuckOff", "4.2.3.9.7.6.0", false},
	{"lampTestActivation", "4.2.3.9.7.7.0", true},
	{"fanFailures", "4.2.3.9.7.8.0", false},
	{"fanTestActivation", "4.2.3.9.7.9.0", true},
	{"controllerErrorStatus", "4.2.3.9.7.10.0", false},
	{"signVolts", "4.2.3.9.8.1.0", false},
	{"lowFuelThreshold", "4.2.3.9.8.2.0", true},
	{"fuelLevel", "4.2.3.9.8.3.0", false},
	{"engineRPM", "4.2.3.9.8.4.0", false},
	{"lineVolts", "4.2.3.9.8.5.0", false},
	{"powerSource", "4.2.3.9.8.6.0", false},
	{"tempMinCtrlCabinet", "4.2.3.9.9.1.0", false},
	{"tempMaxCtrlCabinet", "4.2.3.9.9.2.0", false},
	{"tempMinAmbient", "4.2.3.9.9.3.0", false},
	{"tempMaxAmbient", "4.2.3.9.9.4.0", false},
	{"tempMinSignHousing", "4.2.3.9.9.5.0", false},
	{"tempMaxSignHousing", "4.2.3.9.9.6.0", false},
}

// What version 2 (its MIB 02.35) added.
var version2 = []struct {
	name, oid string
	write     bool
}{
	{"monochromeColor", "4.2.3.2.7.0", false},
	{"fontStatus", "4.2.3.3.2.1.8", true},
	{"fontMaxCharacterSize", "4.2.3.3.5.0", false},
	{"defaultFlashOnActivate", "4.2.3.4.17.0", false},
	{"defaultFlashOffActivate", "4.2.3.4.18.0", false},
	{"defaultFontActivate", "4.2.3.4.19.0", false},
	{"defaultJustificationLineActivate", "4.2.3.4.20.0", false},
	{"defaultJustificationPageActivate", "4.2.3.4.21.0", false},
	{"defaultPageOnTimeActivate", "4.2.3.4.22.0", false},
	{"defaultPageOffTimeActivate", "4.2.3.4.23.0", false},
	{"defaultBackgroundRGB", "4.2.3.4.12.0", true},
	{"defaultBackgroundRGBActivate", "4.2.3.4.24.0", false},
	{"defaultForegroundRGB", "4.2.3.4.13.0", true},
	{"defaultForegroundRGBActivate", "4.2.3.4.25.0", false},
	{"dmsColorScheme", "4.2.3.4.11.0", false},
	{"dmsSupportedMultiTags", "4.2.3.4.14.0", false},
	{"dmsMaxNumberPages", "4.2.3.4.15.0", false},
	{"dmsMaxMultiStringLength", "4.2.3.4.16.0", false},
	{"dmsActivateErrorMsgCode", "4.2.3.6.24.0", false},
	{"dmsActivateMessageState", "4.2.3.6.25.0", false},
	{"dmsPowerFailureStatusMap", "4.2.3.9.7.11.0", false},
	{"dmsPowerNumRows", "4.2.3.9.7.12.0", false},
	{"dmsPowerIndex", "4.2.3.9.7.13.1.1", false},
	{"dmsPowerDescription", "4.2.3.9.7.13.1.2", false},
	{"dmsPowerMfrStatus", "4.2.3.9.7.13.1.3", false},
	{"dmsPowerStatus", "4.2.3.9.7.13.1.4", false},
	{"dmsPowerVoltage", "4.2.3.9.7.13.1.5", false},
	{"dmsPowerType", "4.2.3.9.7.13.1.6", false},
	{"dmsClimateCtrlStatusMap", "4.2.3.9.7.14.0", false},
	{"dmsClimateCtrlNumRows", "4.2.3.9.7.16.0", false},
	{"dmsClimateCtrlIndex", "4.2.3.9.7.17.1.1", false},
	{"dmsClimateCtrlDescription", "4.2.3.9.7.17.1.2", false},
	{"dmsClimateCtrlMfrStatus", "4.2.3.9.7.17.1.3", false},
	{"dmsClimateCtrlErrorStatus", "4.2.3.9.7.17.1.4", false},
	{"dmsClimateCtrlOnStatus", "4.2.3.9.7.17.1.5", false},
	{"dmsClimateCtrlTestActivation", "4.2.3.9.7.17.1.6", true},
	{"dmsClimateCtrlAbortReason", "4.2.3.9.7.17.1.7", false},
	{"dmsClimateCtrlType", "4.2.3.9.7.17.1.8", false},
	{"dmsPixelStatusIndex", "4.2.3.9.7.18.1.1", false},
	{"dmsPixelStatus", "4.2.3.9.7.18.1.2", false},
	{"dmsPixelFailureTestRows", "4.2.3.9.7.19.0", false},
	{"dmsPixelFailureMessageRows", "4.2.3.9.7.20.0", false},
	{"dmsLampNumRows", "4.2.3.9.7.23.0", false},
	{"dmsLampIndex", "4.2.3.9.7.24.1.1", false},
	{"dmsLampDescription", "4.2.3.9.7.24.1.2", false},
	{"dmsLampMfrStatus", "4.2.3.9.7.24.1.3", false},
	{"dmsLampStatus", "4.2.3.9.7.24.1.4", false},
	{"dmsLampPixelTop", "4.2.3.9.7.24.1.5", false},
	{"dmsLampPixelLeft", "4.2.3.9.7.24.1.6", false},
	{"dmsLampPixelBottom", "4.2.3.9.7.24.1.7", false},
	{"dmsLampPixelRight", "4.2.3.9.7.24.1.8", false},
	{"dmsDrumStatusMap", "4.2.3.9.7.25.0", false},
	{"dmsDrumNumRows", "4.2.3.9.7.26.0", false},
	{"dmsDrumIndex", "4.2.3.9.7.27.1.1", false},
	{"dmsDrumDescription", "4.2.3.9.7.27.1.2", false},
	{"dmsDrumMfrStatus", "4.2.3.9.7.27.1.3", false},
	{"dmsDrumStatus", "4.2.3.9.7.27.1.4", false},
	{"dmsLightSensorStatusMap", "4.2.3.9.7.28.0", false},
	{"dmsLightSensorNumRows", "4.2.3.9.7.29.0", false},
	{"dmsLightSensorIndex", "4.2.3.9.7.30.1.1", false},
	{"dmsLightSensorDescription", "4.2.3.9.7.30.1.2", false},
	{"dmsLightSensorCurrentReading", "4.2.3.9.7.30.1.3", false},
	{"dmsLightSensorStatus", "4.2.3.9.7.30.1.4", false},
	{"dmsHumiditySensorStatusMap", "4.2.3.9.7.31.0", false},
	{"dmsHumiditySensorNumRows", "4.2.3.9.7.32.0", false},
	{"dmsHumiditySensorIndex", "4.2.3.9.7.33.1.1", false},
	{"dmsHumiditySensorDescription", "4.2.3.9.7.33.1.2", false},
	{"dmsHumiditySensorCurrentReading", "4.2.3.9.7.33.1.3", false},
	{"dmsHumiditySensorStatus", "4.2.3.9.7.33.1.4", false},
	{"dmsTempSensorStatusMap", "4.2.3.9.7.34.0", false},
	{"dmsTempSensorNumRows", "4.2.3.9.7.35.0", false},
	{"dmsTempSensorIndex", "4.2.3.9.7.36.1.1", false},
	{"dmsTempSensorDescription", "4.2.3.9.7.36.1.2", false},
	{"dmsTempSensorCurrentReading", "4.2.3.9.7.36.1.3", false},
	{"dmsTempSensorHighWarningTemperature", "4.2.3.9.7.36.1.4", false},
	{"dmsTempSensorLowWarningTemperature", "4.2.3.9.7.36.1.5", false},
	{"dmsTempSensorHighCriticalTemperature", "4.2.3.9.7.36.1.6", false},
	{"dmsTempSensorLowCriticalTemperature", "4.2.3.9.7.36.1.7", false},
	{"dmsTempSensorStatus", "4.2.3.9.7.36.1.8", false},
	{"dmsTempSensorHighestCriticalTempThreshold", "4.2.3.9.7.37.0", false},
	{"dmsTempSensorLowestCriticalTempThreshold", "4.2.3.9.7.38.0", false},
	{"tempSensorWarningMap", "4.2.3.9.9.7.0", false},
	{"tempSensorCriticalTempMap", "4.2.3.9.9.8.0", false},
	{"dmsGraphicMaxEntries", "4.2.3.10.1.0", false},
	{"dmsGraphicNumEntries", "4.2.3.10.2.0", false},
	{"dmsGraphicMaxSize", "4.2.3.10.3.0", false},
	{"availableGraphicMemory", "4.2.3.10.4.0", false},
	{"dmsGraphicBlockSize", "4.2.3.10.5.0", false},
	{"dmsGraphicIndex", "4.2.3.10.6.1.1", false},
	{"dmsGraphicNumber", "4.2.3.10.6.1.2", true},
	{"dmsGraphicName", "4.2.3.10.6.1.3", true},
	{"dmsGraphicHeight", "4.2.3.10.6.1.4", true},
	{"dmsGraphicWidth", "4.2.3.10.6.1.5", true},
	{"dmsGraphicType", "4.2.3.10.6.1.6", true},
	{"dmsGraphicID", "4.2.3.10.6.1.7", false},
	{"dmsGraphicTransparentEnabled", "4.2.3.10.6.1.8", true},
	{"dmsGraphicTransparentColor", "4.2.3.10.6.1.9", true},
	{"dmsGraphicStatus", "4.2.3.10.6.1.10", true},
	{"dmsGraphicBitmapIndex", "4.2.3.10.7.1.1", false},
	{"dmsGraphicBlockNumber", "4.2.3.10.7.1.2", false},
	{"dmsGraphicBlockBitmap", "4.2.3.10.7.1.3", true},
}

func TestHasAllObjects(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprint("version ", version), func(t *testing.T) { checkObjects(t, version) })
	}
}

func checkObjects(t *testing.T, version int) {
	r := start(t, Config{Version: version, V2c: true})
	objects := slices.Clone(version1)
	if version == 2 {
		// The auxiliary ports moved to NTCIP 1201, and one more is read only.
		objects = slices.DeleteFunc(objects, func(o struct {
			name, oid string
			write     bool
		}) bool {
			return strings.HasPrefix(o.name, "auxIO") || strings.HasPrefix(o.name, "maxAuxIO") || o.name == "dmsMultiOtherErrorDescription"
		})
		objects = append(objects, version2...)
		objects = append(objects, struct {
			name, oid string
			write     bool
		}{"dmsMultiOtherErrorDescription", "4.2.3.6.20.0", false})
	}
	// Rows in every table.
	r.must(".6.3.0", activation(10, 255, r.store(1, "[f1]", 128)))
	r.do(Action{Do: "pixels", Value: 1})
	r.snmp = r.manager(gosnmp.Version2c, "public")
	known := map[string]bool{}
	for _, o := range objects {
		oid := "1.3.6.1.4.1.1206." + o.oid
		known[oid] = true
		if !strings.HasSuffix(oid, ".0") {
			// A sign of LEDs has no lamps or drums.
			if strings.HasPrefix(o.oid, "4.2.3.9.7.24.") || strings.HasPrefix(o.oid, "4.2.3.9.7.27.") {
				continue
			}
			p, err := r.snmp.GetNext([]string{oid})
			if err != nil || !strings.HasPrefix(p.Variables[0].Name, "."+oid+".") {
				t.Errorf("%s has no rows", o.name)
				continue
			}
			oid = p.Variables[0].Name
		}
		p, err := r.snmp.Get([]string{oid})
		if err != nil || p.Variables[0].Type == gosnmp.NoSuchObject || p.Variables[0].Type == gosnmp.NoSuchInstance {
			t.Errorf("%s is missing", o.name)
			continue
		}
		s := r.Sign
		s.mu.Lock()
		got := s.object(parseOID(strings.TrimPrefix(oid, ".")))
		if base, _, _ := strings.Cut(got.name, "."); base != o.name {
			t.Errorf("%s is called %s", o.name, base)
		}
		// A row that can't be written, such as of a permanent message, still
		// belongs to a column that can.
		if !o.write && got.set != nil {
			t.Errorf("%s can be written", o.name)
		}
		if o.write && got.set == nil && strings.HasSuffix(o.oid, ".0") && !strings.HasSuffix(o.name, "groundColor") {
			t.Errorf("%s can't be written", o.name)
		}
		s.mu.Unlock()
	}
	// And nothing else.
	for _, top := range []string{dms, "1.3.6.1.4.1.1206.2"} {
		if err := r.snmp.BulkWalk(top, func(v gosnmp.SnmpPDU) error {
			for oid := v.Name[1:]; ; {
				if known[oid] {
					return nil
				}
				i := strings.LastIndexByte(oid, '.')
				if i < len(top) {
					t.Errorf("%s is not in version %d", v.Name, version)
					return nil
				}
				oid = oid[:i]
			}
		}); err != nil && !(version == 2 && top != dms) {
			t.Error(err)
		}
	}
}

func TestSignsMadeOfModules(t *testing.T) {
	for _, kind := range []string{"line", "char"} {
		r := start(t, Config{Kind: kind})
		r.wantNum(".3.2.1.6.1", 0)
		r.must(".6.3.0", activation(10, 128, r.store(1, "ONE[nl]TWO[nl]THREE", 128)))
		r.must(".5.8.1.9.3.2", 6)
		r.must(".5.8.1.3.3.2", "1[nl]2[nl]3[nl]4")
		r.must(".5.8.1.9.3.2", 7)
		r.wantNum(".5.8.1.9.3.2", 5)
		r.wantNum(".6.18.0", 5)
	}
}
