//! Loopback-only demonstration. Never use these test credentials in production.
use axum::{
    Json, Router,
    extract::{Query, State},
    http::{HeaderMap, StatusCode, header},
    response::{IntoResponse, Response},
    routing::get,
};
use base64::{Engine, engine::general_purpose::STANDARD};
use reqwest::Client;
use serde_json::{Value, json};
use std::{collections::HashMap, time::Duration};
use tokio::{
    net::TcpListener,
    time::{Instant, sleep},
};

#[derive(Clone)]
struct Service {
    client: Client,
    mock: String,
    auth: String,
}

async fn upstream(Query(q): Query<HashMap<String, String>>) -> (StatusCode, String) {
    match q["attempt"].as_str() {
        "4" => return (StatusCode::SERVICE_UNAVAILABLE, "busy".into()),
        "8" => sleep(Duration::from_secs(1)).await,
        _ => {}
    }
    (StatusCode::OK, format!("Hello, {}!", q["name"]))
}

async fn probe(service: &Service, name: &str, attempt: u32) -> Value {
    let start = Instant::now();
    let response = service
        .client
        .get(&service.mock)
        .query(&[("name", name), ("attempt", &attempt.to_string())])
        .send()
        .await;
    let (status, content) = match response {
        Ok(reply) => (reply.status().to_string(), reply.text().await.ok()),
        Err(e) if e.is_timeout() => ("timeout".into(), None),
        Err(_) => ("transport error".into(), None),
    };
    json!({"attempt": attempt, "ms": start.elapsed().as_millis(), "status": status, "content": content})
}

async fn hello(
    State(service): State<Service>,
    headers: HeaderMap,
    Query(q): Query<HashMap<String, String>>,
) -> Response {
    if headers.get(header::AUTHORIZATION).map(|v| v.as_bytes()) != Some(service.auth.as_bytes()) {
        return (
            StatusCode::UNAUTHORIZED,
            [(header::WWW_AUTHENTICATE, "Basic realm=\"demo\"")],
        )
            .into_response();
    }
    let name = q.get("name").map(String::as_str).unwrap_or("world");
    let mut report = Vec::new();
    for attempt in 1..=10 {
        report.push(probe(&service, name, attempt).await);
    }
    Json(json!({"hello": name, "attempts": report})).into_response()
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let mock = TcpListener::bind("127.0.0.1:0").await?;
    let api = TcpListener::bind("127.0.0.1:0").await?;
    let credentials = std::fs::read_to_string("users.txt")?;
    let service = Service {
        client: Client::builder()
            .no_proxy()
            .timeout(Duration::from_millis(250))
            .build()?,
        mock: format!("http://{}/", mock.local_addr()?),
        auth: format!("Basic {}", STANDARD.encode(credentials.trim())),
    };
    println!("http://{}/hello", api.local_addr()?);
    tokio::try_join!(
        axum::serve(mock, Router::new().route("/", get(upstream))),
        axum::serve(
            api,
            Router::new()
                .route("/hello", get(hello))
                .with_state(service)
        )
    )?;
    Ok(())
}
