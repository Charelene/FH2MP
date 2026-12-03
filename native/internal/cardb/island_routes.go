package cardb

// Anthem 1.0.0.64's RivalsRouteSelect (RVA 0xe5f5a0) uses the campaign
// tracks for RoadTripLocationId 9 on Storm Island. The existing server
// catalog has those track IDs but may lack the DLC route measurements.
// Each pair gives the waypoint polyline length and start-to-finish
// distance in metres, measured from the installed test03 track routes.
var islandRivalsRoutes = map[int64][2]float64{
	1027: {2123.6, 29.5},
	1028: {1939.5, 12.3},
	1029: {7364.7, 1194.6},
	1032: {5040.0, 2237.8},
	1033: {2597.0, 23.1},
	1034: {2033.3, 13.7},
	1035: {2371.6, 32.4},
	1036: {5175.6, 1617.2},
	1037: {7161.0, 1053.6},
	1038: {7155.0, 2865.8},
	1039: {5728.0, 1645.2},
	1040: {4643.5, 2284.4},
	1041: {5681.7, 3248.2},
	1042: {7749.5, 1949.1},
	1043: {6042.4, 2220.5},
	1044: {6965.0, 2490.6},
	1045: {8962.7, 2553.7},
	1046: {6434.5, 2207.2},
	1047: {5716.5, 3263.9},
	1048: {8103.9, 1228.1},
	1049: {7098.9, 1931.3},
	1050: {3349.6, 29.5},
	1051: {2612.2, 15.2},
	1052: {2816.0, 16.3},
	1053: {2107.9, 17.0},
	1054: {1597.5, 16.6},
}
