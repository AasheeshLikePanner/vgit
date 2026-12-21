# Premiere export fixtures

Unmodified copies of upstream OpenTimelineIO FCP adapter test exports
[`premiere_enable_property.xml`](https://github.com/OpenTimelineIO/otio-fcp-adapter/blob/63824d5ca04dbda81bcced89c9fde6ab0b7e6e36/tests/sample_data/premiere_enable_property.xml)
[`premiere_example.xml`](https://github.com/OpenTimelineIO/otio-fcp-adapter/blob/63824d5ca04dbda81bcced89c9fde6ab0b7e6e36/tests/sample_data/premiere_example.xml),
[`premiere_generators.xml`](https://github.com/OpenTimelineIO/otio-fcp-adapter/blob/63824d5ca04dbda81bcced89c9fde6ab0b7e6e36/tests/sample_data/premiere_generators.xml),
and [`premiere_example_filter.xml`](https://github.com/OpenTimelineIO/otio-fcp-adapter/blob/63824d5ca04dbda81bcced89c9fde6ab0b7e6e36/tests/sample_data/premiere_example_filter.xml),
pinned to commit `63824d5ca04dbda81bcced89c9fde6ab0b7e6e36`, under the
included [Apache 2.0 license](LICENSE).

No referenced media is distributed. Their original Premiere/XML structure
covers enabled flags and split stereo tracks (first file), and explicit
refusal of nests and transitions rather than flattening (second file).
The third file supplies an actual graphic filter and generator; the fourth
is an actual retime filter, inserted into a synthetic timeline for testing.
None demonstrates a live Premiere import or rendering.
