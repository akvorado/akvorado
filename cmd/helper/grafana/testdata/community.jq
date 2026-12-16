def compact: with_entries(select(.value != null and .value != []));
def panel: {
  id,
  type,
  title,
  gridPos,
  datasource: .datasource.uid,
  queries: [.targets[]?.expr],
  panels: [.panels[]? | panel]
} | compact;
{
  inputs: .__inputs,
  id,
  uid,
  title,
  gnetId,
  revision,
  tags,
  links: [.links[] | {title, url, placement} | compact],
  variables: [.templating.list[] | {name, label}],
  panels: [.panels[] | panel]
} | compact
