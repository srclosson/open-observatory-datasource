#!/usr/bin/env python3
"""Build the Weather Desk dashboards (Grafana dashboard v2, tabs layout).

  weather-desk          overview: current conditions map + table, alerts,
                        CWOP personal stations across North America
  weather-station       one station: now, details, alerts at its location,
                        CWOP personal stations nearby

Every tab fits a 1080p screen (<= 21 grid rows). Overview items link to the
station view with its variables set, so the station is picked by clicking a
map point or table row rather than a dropdown.

Only built-in Grafana panels are used, so the dashboards work wherever the
plugin is installed.

Usage: python3 dashboards/build_weather_desk.py   (writes the two JSON files
to provisioning/dashboards/, which Grafana loads at startup)
"""
import json
from pathlib import Path

HERE = Path(__file__).resolve().parent
OUT = HERE.parent / "provisioning" / "dashboards"
GROUP = "stephclosson-openobservatory-datasource"

# The station catalog: the overview map/table and the station view's dropdown.
# Values are network:station for the weather router connector.
STATIONS = [
    ("eccc:CYOW", "Ottawa, ON"), ("eccc:CYYZ", "Toronto, ON"), ("eccc:CYUL", "Montréal, QC"), ("eccc:CYQB", "Québec City, QC"),
    ("eccc:CYHZ", "Halifax, NS"), ("eccc:CYYT", "St. John's, NL"), ("eccc:CYWG", "Winnipeg, MB"), ("eccc:CYQR", "Regina, SK"),
    ("eccc:CYXE", "Saskatoon, SK"), ("eccc:CYYC", "Calgary, AB"), ("eccc:CYEG", "Edmonton, AB"), ("eccc:CYVR", "Vancouver, BC"),
    ("eccc:CYYJ", "Victoria, BC"), ("eccc:CYXY", "Whitehorse, YT"), ("eccc:CYZF", "Yellowknife, NT"), ("eccc:CYFB", "Iqaluit, NU"),
    ("nws:KNYC", "New York, NY"), ("nws:KBOS", "Boston, MA"), ("nws:KDCA", "Washington, DC"), ("nws:KATL", "Atlanta, GA"),
    ("nws:KMIA", "Miami, FL"), ("nws:KORD", "Chicago, IL"), ("nws:KMSP", "Minneapolis, MN"), ("nws:KDFW", "Dallas–Fort Worth, TX"),
    ("nws:KMSY", "New Orleans, LA"), ("nws:KDEN", "Denver, CO"), ("nws:KPHX", "Phoenix, AZ"), ("nws:KSLC", "Salt Lake City, UT"),
    ("nws:KLAX", "Los Angeles, CA"), ("nws:KSEA", "Seattle, WA"), ("nws:KBUF", "Buffalo, NY"), ("nws:PANC", "Anchorage, AK"),
]
ALL_STATIONS = ",".join(v for v, _ in STATIONS)

# Drilldowns set only the station (the router finds its network and place).
STATION_URL = ("/d/weather-station/weather-desk-station?var-station=${__data.fields.source}:${__data.fields.station}"
               "&${__url_time_range}")


def alert_url(source):
    # "network:" with no id: the station view uses the station nearest the alert.
    return (f"/d/weather-station/weather-desk-station?var-station={source}:"
            "&var-lat=${__data.fields.latitude}&var-lon=${__data.fields.longitude}&${__url_time_range}")


TEMP_SCHEME = {"mode": "continuous-BlYlRd"}
LEVELS = {"mode": "absolute", "steps": [
    {"color": "#8ab8ff", "value": None}, {"color": "yellow", "value": 1},
    {"color": "orange", "value": 2}, {"color": "red", "value": 3}, {"color": "purple", "value": 4}]}


def query(connector, params, ref="A"):
    return {"kind": "PanelQuery", "spec": {"refId": ref, "hidden": False, "query": {
        # No datasource ref: Grafana uses the first datasource of this type,
        # so the dashboards work whatever the datasource is named.
        "kind": "DataQuery", "group": GROUP, "version": "v0",
        "spec": {"connectorId": connector, "params": params}}}}


def panel(pid, title, viz, queries, options=None, defaults=None, overrides=None, transformations=None, description=""):
    return {"kind": "Panel", "spec": {
        "id": pid, "title": title, "description": description, "links": [],
        "data": {"kind": "QueryGroup", "spec": {
            "queries": queries,
            "transformations": [{"kind": "Transformation", "group": t[0], "spec": {"options": t[1]}} for t in (transformations or [])],
            "queryOptions": {}}},
        "vizConfig": {"kind": "VizConfig", "group": viz, "version": "", "spec": {
            "options": options or {},
            "fieldConfig": {"defaults": defaults or {}, "overrides": overrides or []}}}}}


def item(name, x, y, w, h):
    return {"kind": "GridLayoutItem", "spec": {"x": x, "y": y, "width": w, "height": h,
                                               "element": {"kind": "ElementReference", "name": name}}}


def tabs(*specs):
    out = []
    for title, items in specs:
        bottom = max(i["spec"]["y"] + i["spec"]["height"] for i in items)
        assert bottom <= 21, f"tab {title!r} is {bottom} rows; keep it on one 1080p screen"
        out.append({"kind": "TabsLayoutTab", "spec": {"title": title,
                    "layout": {"kind": "GridLayout", "spec": {"items": items}}}})
    return {"kind": "TabsLayout", "spec": {"tabs": out}}


def link(title, url):
    return {"title": title, "url": url, "targetBlank": False}


def by_name(name, *props):
    return {"matcher": {"id": "byName", "options": name}, "properties": [{"id": k, "value": v} for k, v in props]}


def markers(name, color, text=None, size=10, rank=False):
    style = {"size": {"fixed": size}, "opacity": 0.9,
             "color": {"field": color, "fixed": "red"},
             "symbol": {"mode": "fixed", "fixed": "img/icons/marker/circle.svg"}}
    if text:
        style["text"] = {"mode": "field", "field": text, "fixed": ""}
        style["textConfig"] = {"fontSize": 11, "offsetY": -14, "textAlign": "center", "textBaseline": "middle"}
    return {"type": "markers", "name": name, "tooltip": True,
            "location": {"mode": "coords", "latitude": "latitude", "longitude": "longitude"},
            "config": {"showLegend": False, "style": style}}


def geomap(layers, lat, lon, zoom):
    return {"view": {"id": "coords", "lat": lat, "lon": lon, "zoom": zoom, "allLayers": True},
            "controls": {"showZoom": True, "mouseWheelZoom": True, "showAttribution": True},
            "tooltip": {"mode": "details"},
            "basemap": {"type": "default", "name": "Basemap"},
            "layers": layers}


def organize(cols, rename=None):
    return ("organize", {"includeByName": {c: True for c in cols},
                         "indexByName": {c: i for i, c in enumerate(cols)},
                         "renameByName": rename or {}})


def dashboard(uid, title, description, variables, elements, layout, links):
    return {
        "apiVersion": "dashboard.grafana.app/v2",
        "kind": "Dashboard",
        "metadata": {"name": uid},
        "spec": {
            "title": title, "description": description,
            "tags": ["weather", "open-observatory"],
            "editable": True, "cursorSync": "Crosshair", "liveNow": False, "preload": False,
            "links": [{"title": t, "type": "link", "icon": "", "tooltip": "", "url": u, "tags": [], "asDropdown": False,
                       "targetBlank": blank, "includeVars": False, "keepTime": keep} for t, u, blank, keep in links],
            "annotations": [{"kind": "AnnotationQuery", "spec": {
                "query": {"kind": "DataQuery", "group": "grafana", "version": "v0", "datasource": {"name": "-- Grafana --"}, "spec": {}},
                "enable": True, "hide": True, "iconColor": "rgba(0, 211, 255, 1)", "name": "Annotations & Alerts",
                "builtIn": True, "legacyOptions": {"type": "dashboard"}}}],
            "timeSettings": {"timezone": "browser", "from": "now-48h", "to": "now", "autoRefresh": "5m",
                             "autoRefreshIntervals": ["1m", "5m", "15m", "30m", "1h"], "hideTimepicker": False,
                             "fiscalYearStartMonth": 0},
            "variables": variables,
            "elements": elements,
            "layout": layout,
        }}


CREDITS = ("Data: ECCC MSC GeoMet (OGL-Canada) · NWS (public domain) · CWOP via NOAA MADIS", "https://api.weather.gc.ca", True, False)
NORTH_AMERICA = "24,-130,62,-52"  # south,west,north,east


def cwop_panels(pid, q, title, view, table_title):
    """A CWOP current-conditions map and table that open the station view."""
    go = [link("Open ${__data.fields.station}", STATION_URL)]
    temp = {"unit": "celsius", "decimals": 1, "color": {**TEMP_SCHEME}, "min": -30, "max": 35}
    cols = ["station", "temperature", "wind", "humidity", "time"]
    rename = {"station": "Station", "temperature": "Temp", "wind": "Wind", "humidity": "RH", "time": "Observed",
              "distance_km": "Away"}
    if "distance_km" in str(q):
        cols.insert(1, "distance_km")
    return (
        panel(pid, title, "geomap", q, options=geomap([markers("CWOP", "temperature", size=6)], *view),
              defaults={**temp, "links": go},
              description="Hobbyist stations of the Citizen Weather Observer Program, quality controlled by NOAA MADIS."),
        panel(pid + 1, table_title, "table", q,
              options={"showHeader": True, "cellHeight": "sm", "sortBy": [{"displayName": "Temp", "desc": True}]},
              overrides=[by_name("station", ("links", go), ("custom.width", 90)),
                         by_name("temperature", ("custom.cellOptions", {"type": "color-text"}), ("color", TEMP_SCHEME),
                                 ("min", -30), ("max", 35), ("decimals", 1)),
                         by_name("humidity", ("decimals", 0)), by_name("distance_km", ("decimals", 1)),
                         by_name("time", ("unit", "dateTimeFromNow"))],
              transformations=[organize(cols, rename)]),
    )


def overview():
    current = [query("weather", {"dataset": "current", "stations": ALL_STATIONS})]
    open_station = [link("Open ${__data.fields.station_name}", STATION_URL)]
    e = {
        "map": panel(1, "Temperature now — click a station", "geomap", current,
                     options=geomap([markers("Stations", "temperature", text="temperature", size=12)], 49, -98, 3.1),
                     defaults={"unit": "celsius", "decimals": 0, "color": {**TEMP_SCHEME}, "min": -30, "max": 35, "links": open_station},
                     transformations=[("merge", {})]),
        "stations": panel(2, "Stations", "table", current,
                          options={"showHeader": True, "cellHeight": "sm", "sortBy": [{"displayName": "Station", "desc": False}]},
                          defaults={"custom": {"cellOptions": {"type": "auto"}, "align": "auto"}},
                          overrides=[
                              by_name("station_name", ("links", open_station), ("custom.width", 210)),
                              by_name("temperature", ("custom.cellOptions", {"type": "color-text"}), ("color", TEMP_SCHEME),
                                      ("min", -30), ("max", 35), ("decimals", 0)),
                              by_name("humidity", ("decimals", 0)), by_name("mslp", ("decimals", 1)),
                              by_name("time", ("unit", "dateTimeFromNow"))],
                          transformations=[("merge", {}),
                                           organize(["station_name", "temperature", "wind", "humidity", "mslp", "time"],
                                                    {"station_name": "Station", "temperature": "Temp", "wind": "Wind",
                                                     "humidity": "RH", "mslp": "Pressure", "time": "Observed"})]),
    }
    alerts = {"ca": [query("eccc", {"dataset": "alerts", "province": "all", "lang": "en"})],
              "us": [query("nws", {"dataset": "alerts", "area": "all"})]}
    for key, src, rank, cols, rename, title in [
        ("ca", "eccc", "type_rank", ["type_rank", "alert", "area", "province", "expires"],
         {"type_rank": "Level", "alert": "Alert", "area": "Region", "province": "Prov.", "expires": "Expires"}, "Environment Canada"),
        ("us", "nws", "severity_rank", ["severity_rank", "event", "area", "expires"],
         {"severity_rank": "Level", "event": "Event", "area": "Area", "expires": "Expires"}, "NWS")]:
        go = [link("Station nearest this alert", alert_url(src))]
        e[f"{key}-map"] = panel(10 + len(e), f"{title} alerts", "geomap", alerts[key],
                                options=geomap([markers("Alerts", rank, size=9)], 56 if key == "ca" else 39, -96, 2.4 if key == "ca" else 2.9),
                                defaults={"color": {"mode": "thresholds"}, "thresholds": LEVELS, "links": go},
                                description="Regions with a mapped area; most NWS alerts are by forecast zone and only listed in the table.")
        e[f"{key}-table"] = panel(10 + len(e), f"{title} alerts", "table", alerts[key],
                                  options={"showHeader": True, "cellHeight": "sm", "sortBy": [{"displayName": "Level", "desc": True}]},
                                  overrides=[by_name(rank, ("custom.cellOptions", {"type": "color-background", "mode": "basic"}),
                                                     ("color", {"mode": "thresholds"}), ("thresholds", LEVELS), ("custom.width", 60)),
                                             by_name("expires", ("unit", "dateTimeFromNow"), ("custom.width", 110)),
                                             by_name("province", ("custom.width", 60)),
                                             by_name("area", ("links", go))],
                                  transformations=[organize(cols, rename)])
    e["cwop-map"], e["cwop-table"] = cwop_panels(
        30, [query("cwop", {"dataset": "current", "bbox": NORTH_AMERICA})],
        "Personal weather stations now — click one", (45, -97, 3.4), "Personal stations")
    layout = tabs(
        ("Conditions", [item("map", 0, 0, 15, 21), item("stations", 15, 0, 9, 21)]),
        ("Backyard (CWOP)", [item("cwop-map", 0, 0, 17, 21), item("cwop-table", 17, 0, 7, 21)]),
        ("Alerts", [item("ca-map", 0, 0, 9, 10), item("ca-table", 9, 0, 15, 10),
                    item("us-map", 0, 10, 9, 11), item("us-table", 9, 10, 15, 11)]),
    )
    return dashboard("weather-desk", "Weather Desk",
                     "Current conditions and alerts across Canada and the US, and thousands of personal weather stations. "
                     "Click a station or alert to open its station view.",
                     [], e, layout, [CREDITS])


def station():
    obs = lambda variables: query("weather", {"dataset": "observations", "station": "${station}",  # noqa: E731
                                                 "lat": "${lat}", "lon": "${lon}", "variables": variables})
    line = {"custom": {"lineWidth": 2, "fillOpacity": 8, "spanNulls": 3600000, "showPoints": "never"},
            "displayName": "${__series.name}"}
    ts_opts = {"legend": {"displayMode": "list", "placement": "bottom"}, "tooltip": {"mode": "multi"}}

    def ts(pid, title, variables, unit, overrides=None):
        return panel(pid, title, "timeseries", [obs(variables)], options=ts_opts, defaults={**line, "unit": unit}, overrides=overrides)

    alerts = [query("weather", {"dataset": "alerts", "station": "${station}", "lat": "${lat}", "lon": "${lon}"})]
    def stat(text_mode, color_mode):
        return {"reduceOptions": {"values": False, "calcs": ["lastNotNull"], "fields": ""},
                "orientation": "auto", "textMode": text_mode, "colorMode": color_mode, "graphMode": "area",
                "justifyMode": "auto", "wideLayout": True, "showPercentChange": False}

    # Series names come from the plugin's shared variable table (NWS, ECCC, CWOP alike).
    pts = ["N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE", "S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"]
    compass = [{"type": "range", "options": {"from": max(0, i * 22.5 - 11.25), "to": i * 22.5 + 11.25,
                                             "result": {"text": pt, "index": i}}} for i, pt in enumerate(pts)]
    compass.append({"type": "range", "options": {"from": 348.75, "to": 360, "result": {"text": "N", "index": 16}}})
    e = {
        "now": panel(1, "Now · ${station:text}", "stat", [obs("temperature")],
                     options=stat("value", "value"),
                     defaults={"unit": "celsius", "decimals": 0, "color": {**TEMP_SCHEME}, "min": -30, "max": 35,
                               "displayName": "${__series.name}"},
                     description="Latest temperature in the time range; the sparkline shows its trend."),
        "conditions": panel(11, "Conditions", "stat", [obs("wind_speed,wind_gust,wind_direction,humidity,dewpoint,mslp")],
                            options=stat("value_and_name", "none"),
                            # fieldMinMax: each sparkline gets its own scale (pressure ~1000 would flatten the rest).
                            defaults={"displayName": "${__series.name}", "decimals": 0, "fieldMinMax": True,
                                      "color": {"mode": "fixed", "fixedColor": "#8ab8ff"}},
                            overrides=[by_name("Wind speed", ("unit", "velocitykmh")),
                                       by_name("Wind gust", ("unit", "velocitykmh")),
                                       by_name("Wind direction", ("mappings", compass)),
                                       by_name("Relative humidity", ("unit", "humidity")),
                                       by_name("Dew point", ("unit", "celsius")),
                                       by_name("Sea-level pressure", ("unit", "pressurehpa"), ("decimals", 1))],
                            description="Latest values; the sparklines show the trend over the time range (pressure tendency, gusts)."),
        "temp": ts(2, "Temperature and dew point", "temperature,dewpoint", "celsius",
                   [{"matcher": {"id": "byName", "options": "Dew point"},
                     "properties": [{"id": "custom.lineStyle", "value": {"fill": "dash", "dash": [8, 6]}}]}]),
        "wind": ts(3, "Wind", "wind_speed,wind_gust", "velocitykmh",
                   [{"matcher": {"id": "byName", "options": "Wind gust"},
                     "properties": [{"id": "custom.drawStyle", "value": "points"}, {"id": "custom.pointSize", "value": 5}]}]),
        "pressure": ts(4, "Sea-level pressure", "mslp", "pressurehpa"),
        "humidity": ts(5, "Relative humidity", "humidity", "humidity"),
        "visibility": ts(6, "Visibility", "visibility", "lengthkm"),
        "precip": panel(7, "Precipitation (hourly)", "timeseries", [obs("precipitation")], options=ts_opts,
                        defaults={**line, "unit": "lengthmm", "custom": {**line["custom"], "drawStyle": "bars", "fillOpacity": 70}}),
        "direction": panel(8, "Wind direction", "timeseries", [obs("wind_direction")], options=ts_opts,
                           defaults={**line, "unit": "degree", "min": 0, "max": 360,
                                     "custom": {**line["custom"], "drawStyle": "points", "pointSize": 4}}),
        "alert-map": panel(9, "Alerts covering this location", "geomap", alerts,
                           options=geomap([markers("Alerts", "type_rank", size=10), markers("NWS", "severity_rank", size=10)], 50, -95, 3),
                           defaults={"color": {"mode": "thresholds"}, "thresholds": LEVELS}),
        "alert-table": panel(10, "Alerts covering this location", "table", alerts,
                             options={"showHeader": True, "cellHeight": "md"},
                             overrides=[by_name("expires", ("unit", "dateTimeFromNow")),
                                        by_name("text", ("custom.cellOptions", {"type": "auto", "wrapText": True})),
                                        by_name("description", ("custom.cellOptions", {"type": "auto", "wrapText": True}))],
                             transformations=[organize(["alert", "event", "headline", "area", "expires", "text", "description", "instruction"],
                                                       {"alert": "Alert", "event": "Event", "headline": "Headline", "area": "Area",
                                                        "expires": "Expires", "text": "Details", "description": "Details",
                                                        "instruction": "What to do"})]),
    }
    e["near-map"], e["near-table"] = cwop_panels(
        20, [query("weather", {"dataset": "nearby", "station": "${station}", "lat": "${lat}", "lon": "${lon}",
                               "radius_km": "30"})],
        "Personal weather stations within 30 km", (0, 0, 9), "Nearest first")
    e["near-map"]["spec"]["vizConfig"]["spec"]["options"]["view"] = {"id": "fit", "lat": 0, "lon": 0, "zoom": 9,
                                                                      "allLayers": True}
    e["near-table"]["spec"]["vizConfig"]["spec"]["options"]["sortBy"] = [{"displayName": "Away", "desc": False}]
    variables = [
        {"kind": "CustomVariable", "spec": {
            "name": "station", "label": "Station",
            "description": "Pick a station, or type network:id (eccc:CYQM, nws:KBTV, cwop:AS437)",
            # Commas separate options, so escape the ones in place names ("Ottawa, ON").
            "query": ",".join(f"{t.replace(',', chr(92) + ',')} : {v}" for v, t in STATIONS),
            "current": {"text": STATIONS[0][1], "value": STATIONS[0][0]},
            "options": [{"selected": i == 0, "text": t, "value": v} for i, (v, t) in enumerate(STATIONS)],
            "multi": False, "includeAll": False, "hide": "dontHide", "skipUrlSync": False, "allowCustomValue": True}},
        {"kind": "TextVariable", "spec": {"name": "lat", "label": "Latitude", "query": "", "current": {"text": "", "value": ""},
                                          "hide": "hideVariable", "skipUrlSync": False}},
        {"kind": "TextVariable", "spec": {"name": "lon", "label": "Longitude", "query": "", "current": {"text": "", "value": ""},
                                          "hide": "hideVariable", "skipUrlSync": False}},
    ]
    layout = tabs(
        ("Now", [item("now", 0, 0, 8, 5), item("conditions", 0, 5, 8, 7), item("temp", 8, 0, 16, 12), item("wind", 0, 12, 12, 9), item("pressure", 12, 12, 12, 9)]),
        ("Details", [item("humidity", 0, 0, 12, 10), item("visibility", 12, 0, 12, 10),
                     item("precip", 0, 10, 12, 11), item("direction", 12, 10, 12, 11)]),
        ("Alerts here", [item("alert-map", 0, 0, 9, 21), item("alert-table", 9, 0, 15, 21)]),
        ("Nearby (CWOP)", [item("near-map", 0, 0, 14, 21), item("near-table", 14, 0, 10, 21)]),
    )
    return dashboard("weather-station", "Weather Desk · Station",
                     "One station's conditions and the alerts covering it. Opened from Weather Desk with the station set.",
                     variables, e, layout,
                     [("← Weather Desk", "/d/weather-desk/weather-desk", False, True), CREDITS])


if __name__ == "__main__":
    for d in (overview(), station()):
        path = OUT / f"{d['metadata']['name']}.json"
        path.write_text(json.dumps(d, indent=2, ensure_ascii=False) + "\n")
        print(path.name, len(d["spec"]["elements"]), "panels,", [t["spec"]["title"] for t in d["spec"]["layout"]["spec"]["tabs"]])
