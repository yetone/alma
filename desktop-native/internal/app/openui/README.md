# OpenUI desktop assets

The desktop build embeds the unmodified browser bundle and stylesheet from
[`@openuidev/browser-bundle` 0.2.4](https://www.npmjs.com/package/@openuidev/browser-bundle/v/0.2.4).
The library and its React runtime run inside an existing untrusted MyGo
widget WebView. The host passes OpenUI Lang to the renderer as data.
`render.js` is Alma's adapter. Normal builds need neither npm nor a CDN.

To reproduce the two compressed files and license from this directory
with npm, GNU tar and gzip, run

```sh
set -eu
pkg=$(npm pack --ignore-scripts --silent @openuidev/browser-bundle@0.2.4)
echo "313c3714f16703251c2c99f50a49acba6c3da32e8428af0c18972c72af3c8027  $pkg" | sha256sum -c -
for file in openui-bundle.min.js openui-styles.css; do
  tar -xOf "$pkg" "package/dist/$file" | gzip -n -9 > "$file.gz"
done
tar -xOf "$pkg" package/LICENSE > LICENSE
```
