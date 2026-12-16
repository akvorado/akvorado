def compact: with_entries(select(.value != null));
.spec as $s | {
  apiVersion,
  name: .metadata.name,
  title: $s.title,
  tags: $s.tags,
  links: [$s.links[] | {title, url} | compact],
  variables: [$s.variables[].spec | {name, label}],
  rows: [$s.layout.spec.rows[].spec | {
    title,
    collapse,
    layout: .layout.kind,
    panels: [.layout.spec.items[].spec | . as $item | $s.elements[.element.name].spec | {
      title,
      type: .vizConfig.group,
      unit: .vizConfig.spec.fieldConfig.defaults.unit,
      position: (if $item.x != null then [$item.x, $item.y, $item.width, $item.height] else null end),
      onlyWithData: $item.conditionalRendering.spec.items[0].spec.value,
      queries: [.data.spec.queries[].spec.query | "\(.datasource.name): \(.spec.expr)"]
    } | compact]
  }]
}
