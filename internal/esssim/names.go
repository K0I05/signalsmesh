package esssim

import "strings"

// enumerations are the names of the numbers that objects hold, for the log
// on the web page.
var enumerations = func() map[string][]string {
	out := map[string][]string{}
	for _, e := range []struct{ objects, names string }{
		{"essNtcipCategory",
			"- other permanent transportable mobile"},
		{"essWindSituation windSensorSituation",
			"- other unknown calm lightBreeze moderateBreeze strongBreeze gale moderateGale strongGale stormWinds hurricaneForceWinds gustyWinds"},
		{"essPrecipYesNo precipitationSensorPrecipYesNo",
			"- precip noPrecip error"},
		{"essPrecipSituation precipitationSensorPrecipSituation",
			"- other unknown noPrecipitation unidentifiedSlight unidentifiedModerate unidentifiedHeavy snowSlight snowModerate snowHeavy rainSlight rainModerate rainHeavy frozenPrecipitationSlight frozenPrecipitationModerate frozenPrecipitationHeavy"},
		{"essCloudSituation",
			"- overcast cloudy partlyCloudy mostlyClear clear"},
		{"essVisibilitySituation",
			"- other unknown clear fogNotPatchy patchyFog blowingSnow smoke seaSpray vehicleSpray blowingDustOrSand sunGlare swarmsOfInsects"},
		{"essPavementType",
			"- other unknown asphalt openGradedAsphalt concrete steelBridge concreteBridge asphaltOverlayBridge timberBridge"},
		{"essPavementSensorType",
			"- other contactPassive contactActive infrared radar vibrating microwave laser"},
		{"essSurfaceStatus",
			"- other error dry traceMoisture wet chemicallyWet iceWarning iceWatch snowWarning snowWatch absorption dew frost absorptionAtDewpoint"},
		{"essSurfaceBlackIceSignal",
			"- other noIce blackIce detectorError"},
		{"essPavementSensorError",
			"- other none noResponse cutCable shortCircuit dirtyLens"},
		{"essSubSurfaceType",
			"- other unknown concrete asphalt openGradedAsphalt gravel clay loam sand permafrost variousAggregates air"},
		{"essSubSurfaceSensorError",
			"- other none noResponse cutCable shortCircuit"},
		{"essMobileObservationGroundState",
			"- other dry moist wet flooded frozen glaze dustySandy veryDry icy patchyWetSnow moderateWetSnowCover fullWetSnowCover patchyDrySnow moderateDrySnowCover fullDrySnowCover driftingSnow unknown"},
		{"essMobileObservationPavement",
			"- other dry wet puddles shallowStandingWater shallowFlowingWater deepStandingWater deepFlowingWater dustingFreshSnow moderateFreshSnow deepFreshSnow plowedSnow slush packedSnowPatches packedSnow lightSnowDrifts moderateSnowDrifts heavySnowDrifts frost icePatches moderatelyIcy heavyIcing blackIce sheetIce frozenSlush"},
		{"essPaveTreatProductType",
			"- other sand dirt gravel cinders water enhancedSalts naCl caCl mgCl cMA kAC naFormate naA"},
		{"essPaveTreatProductForm",
			"- other dry prewet liquid"},
		{"ptsOperationalMode ptsOperationalModeV3",
			"- off manual automatic"},
		{"ptsCommandState ptsCommandStateV3",
			"- other inactive activate"},
		{"ptsSprayerState",
			"- other inactive active"},
		{"ptsError",
			"- other ok genericError tankLow"},
		{"essSnapshotCameraCommand",
			"- ready captureSnapshot"},
		{"essSnapshotCameraError",
			"- none hardware insufficientMemory"},
		{"pavementSensorSurfaceCondition",
			"- other error dry moist chemicallyMoist wet chemicallyWet standingWater frost slush snow ice noReport"},
		{"pavementSensorForecastCondition",
			"- other error noAdvisory iceAdvisory slushAdvisory freezeAdvisory freezeHazard noReport"},
		{"essMobileObservationGroundStateV4",
			"- other dry moist wet flooded frozen glaze dustySandy veryDry icy patchyWetSnow moderateWetSnowCover fullWetSnowCover patchyDrySnow moderateDrySnowCover fullDrySnowCover driftingSnow unknown puddles standingWater flowingWater freshSnow plowedSnow slush"},
		{"essMobileObservationPavementV4",
			"- other dry wet puddles shallowStandingWater shallowFlowingWater deepStandingWater deepFlowingWater dustingFreshSnow moderateFreshSnow deepFreshSnow plowedSnow slush packedSnowPatches packedSnow lightSnowDrifts moderateSnowDrifts heavySnowDrifts frost icePatches moderatelyIcy heavyIcing blackIce sheetIce frozenSlush absorption absorptionAtDewpoint bareAndDry bareAndWet blowingsnow chemicallyWet dew damp wetSlush"},
	} {
		for _, o := range strings.Fields(e.objects) {
			out[o] = strings.Fields(e.names)
		}
	}
	return out
}()
