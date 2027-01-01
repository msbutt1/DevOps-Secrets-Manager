use crate::api::ApiClient;
use crate::cli::resolve;
use crate::utils::{print_json, OutputFormat, TablePrinter};
use anyhow::{Context, Result};

pub async fn list(client: &ApiClient, vault: &str, output: OutputFormat) -> Result<()> {
    let environments = resolve::with_vault_id(client, vault, |id| async move {
        client.list_environments(&id).await
    })
    .await
    .with_context(|| format!("Failed to list environments for vault '{vault}'"))?;

    if output == OutputFormat::Json {
        return print_json(&environments);
    }

    if environments.is_empty() {
        println!("No environments found in vault '{}'.", vault);
        return Ok(());
    }

    TablePrinter::print_environments(&environments);
    Ok(())
}

pub async fn create(
    client: &ApiClient,
    vault: &str,
    name: &str,
    description: Option<&str>,
) -> Result<()> {
    let vault = resolve::vault(client, vault).await?;
    let env = client
        .create_environment(&vault.id, name, description)
        .await
        .with_context(|| {
            format!(
                "Failed to create environment '{name}' in vault '{}'",
                vault.name
            )
        })?;
    println!(
        "Created environment '{}' in vault '{}'.",
        env.name, vault.name
    );
    println!("ID: {}", env.id);
    Ok(())
}
