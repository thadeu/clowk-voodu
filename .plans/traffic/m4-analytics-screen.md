# M4: tela Traffic Analytics

**Objetivo:** a tela aprovada, com dados reais.

## Tarefas

1. Rotas `/traffic`, `/traffic/waf` e `/traffic/configurations`; item **Traffic** no grupo Org da sidebar, ao lado de Metrics; abas no topo. WAF e Configurations só aparecem quando existirem.
2. `Voodu::Client`: `traffic_summary`, `traffic_series`, `traffic_top`.
3. `TrafficPageData`: consulta os servidores em paralelo, com timeout curto, e soma. Um servidor fora do ar não derruba a tela: um aviso diz qual ficou de fora.
4. Componentes Phlex: KPI com sparkline, barras empilhadas, lista com barra, mapa em SVG, tabela de hosts, chips de filtro. Reusar `Components::UI::*` primeiro.
5. Filtros na URL, com Turbo Frame e polling de 30s, como em Metrics. Clicar em qualquer linha filtra a página.
6. Permissões:
   - Member vê só os servidores que recebeu;
   - IPs só para Admin e Owner (capacidade nova `read_traffic_ips`).
7. Garantia do IP: resposta com `no-store`, sem cache Rails e com o parâmetro `ip` filtrado do log da aplicação.
8. Plano Free limitado a 24h, na consulta e não só no botão.
9. Estados: coleta desligada (com o passo para ligar), sem tráfego, plugin antigo, PAT sem escopo.
10. CLAUDE.md da webui: registrar as cores de Traffic.

## Testes

- `TrafficPageData`: soma de dois servidores, um fora do ar, filtro sem resultado sem `NaN`.
- Controller: Member não recebe IP nem pedindo pela URL.
- Tela em 360px, nos temas dark e light, com captura.

## Pronto quando

- Você passa uma semana sem abrir o Analytics da Cloudflare para responder "quem está batendo no meu host".
